// Tirofijo · control de cámaras IP (Reolink) para la galería del PC (pc.html).
// Escucha solo en este PC (127.0.0.1:1985). La galería le manda la orden y él la pasa a la API de la cámara,
// porque el navegador no puede hablar directamente con la cámara.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const version = "1.0"

var listen = "127.0.0.1:1985"

type session struct {
	token string
	until time.Time
}

var (
	mu       sync.Mutex
	sessions = map[string]*session{}
	client   = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: nil}}
)

// Solo cámaras de la red local (o este mismo PC, para pruebas).
func hostOK(h string) bool {
	host := h
	if hh, _, err := net.SplitHostPort(h); err == nil {
		host = hh
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.To4() != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

func originOK(o string) bool {
	if o == "" || o == "null" {
		return true
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "localhost" || h == "127.0.0.1"
}

type camReply []struct {
	Cmd   string          `json:"cmd"`
	Code  int             `json:"code"`
	Value json.RawMessage `json:"value"`
	Error *struct {
		Detail  string `json:"detail"`
		RspCode int    `json:"rspCode"`
	} `json:"error"`
}

func post(u string, body []byte) ([]byte, error) {
	resp, err := client.Post(u, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("la cámara respondió %d", resp.StatusCode)
	}
	return b, nil
}

func login(host, user, pass string) (string, error) {
	body, _ := json.Marshal([]any{map[string]any{"cmd": "Login", "action": 0,
		"param": map[string]any{"User": map[string]any{"Version": "0", "userName": user, "password": pass}}}})
	b, err := post("http://"+host+"/cgi-bin/api.cgi?cmd=Login", body)
	if err != nil {
		return "", err
	}
	var r []struct {
		Code  int `json:"code"`
		Value struct {
			Token struct {
				Name      string  `json:"name"`
				LeaseTime float64 `json:"leaseTime"`
			} `json:"Token"`
		} `json:"value"`
		Error *struct {
			Detail string `json:"detail"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &r); err != nil || len(r) == 0 {
		return "", errors.New("respuesta de login no válida")
	}
	if r[0].Code != 0 || r[0].Value.Token.Name == "" {
		d := "usuario o contraseña incorrectos"
		if r[0].Error != nil && r[0].Error.Detail != "" {
			d = r[0].Error.Detail
		}
		return "", errors.New("login: " + d)
	}
	lease := r[0].Value.Token.LeaseTime
	if lease <= 0 {
		lease = 3600
	}
	mu.Lock()
	sessions[host+"|"+user+"|"+pass] = &session{r[0].Value.Token.Name, time.Now().Add(time.Duration(lease-60) * time.Second)}
	mu.Unlock()
	return r[0].Value.Token.Name, nil
}

func token(host, user, pass string, fresh bool) (string, error) {
	k := host + "|" + user + "|" + pass
	mu.Lock()
	s := sessions[k]
	mu.Unlock()
	if !fresh && s != nil && time.Now().Before(s.until) {
		return s.token, nil
	}
	return login(host, user, pass)
}

func needsLogin(b []byte) bool {
	var r camReply
	if json.Unmarshal(b, &r) != nil {
		return false
	}
	for _, x := range r {
		if x.Error != nil && (x.Error.RspCode == -6 || strings.Contains(strings.ToLower(x.Error.Detail), "login")) {
			return true
		}
	}
	return false
}

func call(host, user, pass, cmd string, body []byte) ([]byte, error) {
	tok, err := token(host, user, pass, false)
	if err != nil {
		// cámaras antiguas sin token: usuario y contraseña en la dirección
		q := url.Values{"cmd": {cmd}, "user": {user}, "password": {pass}}
		b, err2 := post("http://"+host+"/cgi-bin/api.cgi?"+q.Encode(), body)
		if err2 != nil || needsLogin(b) {
			return nil, err
		}
		return b, nil
	}
	q := url.Values{"cmd": {cmd}, "token": {tok}}
	b, err := post("http://"+host+"/cgi-bin/api.cgi?"+q.Encode(), body)
	if err == nil && needsLogin(b) {
		if tok, err = token(host, user, pass, true); err != nil {
			return nil, err
		}
		q.Set("token", tok)
		b, err = post("http://"+host+"/cgi-bin/api.cgi?"+q.Encode(), body)
	}
	return b, err
}

func cors(w http.ResponseWriter, r *http.Request) bool {
	o := r.Header.Get("Origin")
	if !originOK(o) {
		http.Error(w, `{"error":"origen no permitido"}`, http.StatusForbidden)
		return false
	}
	if o != "" {
		w.Header().Set("Access-Control-Allow-Origin", o)
		w.Header().Set("Vary", "Origin")
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.Header().Set("Access-Control-Allow-Private-Network", "true")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return false
	}
	return true
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func main() {
	if len(os.Args) > 1 {
		listen = os.Args[1]
	}
	http.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		if !cors(w, r) {
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "app": "tirofijo_cam", "ver": version})
	})
	http.HandleFunc("/reolink", func(w http.ResponseWriter, r *http.Request) {
		if !cors(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			fail(w, 405, "usa POST")
			return
		}
		var in struct {
			Host string          `json:"host"`
			User string          `json:"user"`
			Pass string          `json:"pass"`
			Body json.RawMessage `json:"body"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
			fail(w, 400, "petición no válida")
			return
		}
		if !hostOK(in.Host) {
			fail(w, 400, "solo cámaras de la red local (IP): "+in.Host)
			return
		}
		var cmds []struct {
			Cmd string `json:"cmd"`
		}
		if json.Unmarshal(in.Body, &cmds) != nil || len(cmds) == 0 || cmds[0].Cmd == "" || cmds[0].Cmd == "Login" {
			fail(w, 400, "orden no válida")
			return
		}
		b, err := call(in.Host, in.User, in.Pass, cmds[0].Cmd, in.Body)
		if err != nil {
			log.Printf("%s %s: %v", in.Host, cmds[0].Cmd, err)
			fail(w, 502, err.Error())
			return
		}
		log.Printf("%s %s", in.Host, cmds[0].Cmd)
		w.Write(b)
	})
	log.Printf("Tirofijo · control de cámaras %s en http://%s (deja esta ventana abierta)", version, listen)
	log.Fatal(http.ListenAndServe(listen, nil))
}
