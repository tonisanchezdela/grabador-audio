# tirofijo_cam

Servidor pequeño de la galería que usa Tirofijo PC (`pc.html`):

1. **Control de cámaras IP Reolink**: zoom, enfoque, foco blanco, infrarrojos, color y brillo. Hace falta porque el navegador no puede mandar órdenes directamente a la cámara. Solo acepta órdenes de este mismo PC y solo las reenvía a cámaras de la red local.
2. **Pantallas de los puestos** (v2): `pc.html` publica el estado de cada puesto (`POST /pub`, solo desde este PC) y la tablet de cada puesto lo recibe en directo (`GET /sub?p=<puesto>`, eventos SSE; `GET /estado`), de solo lectura, desde la red local. La tablet abre `pc.html?ver=<puesto>`.

3. **Pedidos de la tablet** (v2.2): en una tirada independiente, la tablet del puesto pide al máster zoom, enfoque, brillo o foco de su cámara (`GET /pide?p=<puesto>&a=zoom|focus|af|bright|foco&d=<n>`, red local). `pc.html` los recoge (`GET /pedidos`, solo desde este PC), los hace con su control de la cámara y responde (`POST /hecho`); la tablet lee la respuesta (`GET /hecho?id=<n>`).

- Escucha en el puerto 1985 (todas las interfaces, para las tablets).
- `pc.html` saca la IP, el usuario y la clave de cada cámara de go2rtc (`go2rtc.yaml`).
- Los lanzadores de los kits (`Iniciar_galeria.bat` / `.command`) lo arrancan solos.

Compilar (Go 1.22+):

```
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o tirofijo_cam.exe .
GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o tirofijo_cam_arm64 .
GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o tirofijo_cam_amd64 .
```
