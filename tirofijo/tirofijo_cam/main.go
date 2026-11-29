// Tirofijo · servidor de la galería para el PC central (pc.html).
//  1. Control de cámaras IP Reolink: pc.html le manda la orden y él la pasa a la API de la cámara
//     (el navegador no puede hablar directamente con la cámara). Solo desde este PC.
//  2. Pantallas de los puestos (v2): pc.html publica el estado de cada puesto (/pub, solo desde este PC) y las
//     tablets de los puestos lo reciben en directo (/sub, red local, solo lectura).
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

const version = "2.1"

var listen = ":1985"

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
// la petición viene de este mismo PC
func local(r *http.Request) bool {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// ---------- estado de los puestos para sus pantallas ----------
type sub struct {
	name string
	ch   chan []byte
}

var (
	hubMu   sync.Mutex
	glob    json.RawMessage
	puestos = map[string]json.RawMessage{}
	seen    = map[string]time.Time{}
	subs    = map[*sub]bool{}
	tablets = map[string]time.Time{} // (2.1) tablet de cada puesto esperando en el menú: /estado?p=<puesto>
)

func frame(name string) []byte {
	b, _ := json.Marshal(map[string]any{"g": glob, "p": puestos[name], "t": time.Now().UnixMilli()})
	return b
}

func publish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		G json.RawMessage            `json:"g"`
		P map[string]json.RawMessage `json:"p"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&in); err != nil {
		fail(w, 400, "estado no válido")
		return
	}
	hubMu.Lock()
	if len(in.G) > 0 {
		glob = in.G
	}
	now := time.Now()
	for k, v := range in.P {
		puestos[k] = v
		seen[k] = now
	}
	for s := range subs {
		f := frame(s.name)
		select {
		case s.ch <- f:
		default: // pantalla lenta: se descarta el más viejo
			select {
			case <-s.ch:
			default:
			}
			select {
			case s.ch <- f:
			default:
			}
		}
	}
	n := len(subs)
	hubMu.Unlock()
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "pantallas": n})
}

func estado(w http.ResponseWriter, r *http.Request) {
	hubMu.Lock()
	if p := r.URL.Query().Get("p"); p != "" && len(p) < 100 {
		tablets[p] = time.Now()
	}
	tb := map[string]float64{}
	for k, t := range tablets {
		if time.Since(t) < time.Minute {
			tb[k] = time.Since(t).Seconds()
		}
	}
	g := glob
	ps := map[string]float64{}
	for k, t := range seen {
		ps[k] = time.Since(t).Seconds()
	}
	n := map[string]int{}
	for s := range subs {
		n[s.name]++
	}
	hubMu.Unlock()
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "app": "tirofijo_cam", "ver": version, "puestos": ps, "pantallas": n, "tablets": tb, "g": g})
}

func subscribe(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		fail(w, 500, "sin streaming")
		return
	}
	name := r.URL.Query().Get("p")
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	s := &sub{name, make(chan []byte, 4)}
	hubMu.Lock()
	subs[s] = true
	first := frame(name)
	hubMu.Unlock()
	defer func() { hubMu.Lock(); delete(subs, s); hubMu.Unlock() }()
	fmt.Fprintf(w, "retry: 2000\ndata: %s\n\n", first)
	fl.Flush()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case f := <-s.ch:
			fmt.Fprintf(w, "data: %s\n\n", f)
			fl.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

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

// pantallas de los puestos: lectura desde cualquier equipo de la red local
func corsAll(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Private-Network", "true")
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		w.WriteHeader(http.StatusNoContent)
		return false
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	return true
}

func cors(w http.ResponseWriter, r *http.Request) bool {
	o := r.Header.Get("Origin")
	if !local(r) {
		http.Error(w, `{"error":"solo desde este PC"}`, http.StatusForbidden)
		return false
	}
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
		if !corsAll(w, r) {
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "app": "tirofijo_cam", "ver": version})
	})
	http.HandleFunc("/pub", func(w http.ResponseWriter, r *http.Request) {
		if !cors(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			fail(w, 405, "usa POST")
			return
		}
		publish(w, r)
	})
	http.HandleFunc("/estado", func(w http.ResponseWriter, r *http.Request) {
		if corsAll(w, r) {
			estado(w, r)
		}
	})
	http.HandleFunc("/sub", func(w http.ResponseWriter, r *http.Request) {
		if corsAll(w, r) {
			subscribe(w, r)
		}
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
	log.Printf("Tirofijo · servidor de la galería %s en el puerto %s (deja esta ventana abierta)", version, listen)
	log.Fatal(http.ListenAndServe(listen, nil))
}
