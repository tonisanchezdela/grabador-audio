package main

// 2.3 · Carpeta de grabaciones fija: <carpeta de tirofijo_cam>\Grabaciones (C:\Tirofijo\Grabaciones).
// El navegador no puede escribir en una carpeta del disco sin que se elija a mano cada vez, así que pc.html
// guarda aquí (solo desde este PC) los vídeos de cada tirada, sus .json, los informes y las clasificaciones,
// y lee de aquí las repeticiones (🎬).
//   GET  /archivos?op=info                 → {"root": "C:\\Tirofijo\\Grabaciones"}
//   GET  /archivos?op=list&p=<carpeta>     → [{"n":nombre,"d":esCarpeta,"s":tamaño}]
//   GET  /archivos?op=stat&p=<ruta>        → 200 si existe
//   GET  /archivos?op=get&p=<ruta>         → el archivo
//   POST /archivos?op=mkdir&p=<carpeta>
//   POST /archivos?op=put&p=<ruta>[&append=1]  (cuerpo = datos; append añade al final)

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var grabRoot string

func initGrab() {
	dir := "."
	if exe, err := os.Executable(); err == nil {
		dir = filepath.Dir(exe)
	}
	grabRoot, _ = filepath.Abs(filepath.Join(dir, "Grabaciones"))
	_ = os.MkdirAll(grabRoot, 0o755)
}

// ruta relativa segura dentro de grabRoot
func grabPath(rel string) (string, error) {
	rel = strings.ReplaceAll(rel, "\\", "/")
	for _, part := range strings.Split(rel, "/") {
		if part == ".." || strings.ContainsAny(part, ":*?\"<>|") {
			return "", errors.New("ruta no válida")
		}
	}
	p := filepath.Join(grabRoot, filepath.FromSlash(strings.Trim(rel, "/")))
	if p != grabRoot && !strings.HasPrefix(p, grabRoot+string(os.PathSeparator)) {
		return "", errors.New("ruta no válida")
	}
	return p, nil
}

func archivos(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	op := q.Get("op")
	if op == "info" {
		json.NewEncoder(w).Encode(map[string]string{"root": grabRoot})
		return
	}
	p, err := grabPath(q.Get("p"))
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	switch op {
	case "list":
		es, err := os.ReadDir(p)
		if err != nil {
			fail(w, 404, "no existe")
			return
		}
		out := []map[string]any{}
		for _, e := range es {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			var s int64
			if fi, err := e.Info(); err == nil {
				s = fi.Size()
			}
			out = append(out, map[string]any{"n": e.Name(), "d": e.IsDir(), "s": s})
		}
		json.NewEncoder(w).Encode(out)
	case "stat":
		fi, err := os.Stat(p)
		if err != nil {
			fail(w, 404, "no existe")
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"d": fi.IsDir(), "s": fi.Size()})
	case "get":
		f, err := os.Open(p)
		if err != nil {
			fail(w, 404, "no existe")
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		io.Copy(w, f)
	case "mkdir":
		if r.Method != http.MethodPost {
			fail(w, 405, "usa POST")
			return
		}
		if err := os.MkdirAll(p, 0o755); err != nil {
			fail(w, 500, err.Error())
			return
		}
		json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	case "put":
		if r.Method != http.MethodPost {
			fail(w, 405, "usa POST")
			return
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			fail(w, 500, err.Error())
			return
		}
		flag := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		if q.Get("append") == "1" {
			flag = os.O_CREATE | os.O_WRONLY | os.O_APPEND
		}
		f, err := os.OpenFile(p, flag, 0o644)
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		n, err := io.Copy(f, r.Body)
		f.Close()
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "n": n})
	default:
		fail(w, 400, "op no válida")
	}
}
