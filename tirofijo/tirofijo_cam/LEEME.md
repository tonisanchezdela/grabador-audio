# tirofijo_cam

Programa pequeño que usa Tirofijo PC (`pc.html`) para controlar las cámaras IP Reolink: zoom, enfoque, foco blanco, infrarrojos, color y brillo. Hace falta porque el navegador no puede mandar órdenes directamente a la cámara.

- Escucha solo en este PC (`127.0.0.1:1985`) y solo reenvía órdenes a cámaras de la red local.
- `pc.html` saca la IP, el usuario y la clave de cada cámara de go2rtc (`go2rtc.yaml`).
- Los lanzadores de los kits (`Iniciar_galeria.bat` / `.command`) lo arrancan solos.

Compilar (Go 1.22+):

```
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o tirofijo_cam.exe .
GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o tirofijo_cam_arm64 .
GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o tirofijo_cam_amd64 .
```
