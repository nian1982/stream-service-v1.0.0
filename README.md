# Stream Service — build de validación (Go + ffmpeg)

Implementación mínima pero funcional de la arquitectura descrita en el
documento: **VideoStream** como unidad principal (no el Frame), captura →
encoder → segmentador → buffer circular (DVR) → playlist HLS → clientes.

En este build, la captura/encoding/segmentado/DVR se delega a **ffmpeg**
(su muxer HLS con `hls_flags delete_segments` implementa exactamente el
buffer circular del spec). El código Go se encarga de: el dominio, la
orquestación (arrancar/parar/cambiar de cámara), y exponer todo por HTTP.
Así puedes reemplazar ffmpeg por GStreamer o un encoder propio más adelante
sin tocar el dominio ni la capa HTTP (Clean Architecture / SOLID).

## Estructura

```
internal/
  domain/stream/     -> entidad VideoStream + Config (segment_seconds, dvr_window)
  domain/camera/      -> entidad Camera
  application/capture/ -> caso de uso: Start/Stop/SwitchCamera (usa interfaces, no ffmpeg)
  infrastructure/ffmpeg/ -> implementación real con ffmpeg (Runner)
  infrastructure/camera/  -> descubrimiento de cámaras (config o auto-detect)
  interfaces/http/    -> API REST + servir HLS + servir frontend
cmd/server/main.go    -> wiring
web/index.html        -> frontend simple de validación (hls.js)
cameras.json          -> (opcional) lista manual de cámaras
```

## Requisitos

- Go 1.22+
- **ffmpeg** instalado y en el PATH (`ffmpeg -version` debe funcionar)
- Un navegador que soporte HLS vía JS (Chrome/Firefox/Edge — usamos hls.js)

## Cómo correrlo

```bash
cd streamserver
go run ./cmd/server
```

Por defecto:
- Escucha en `:8080`
- Escribe HLS en `./data/hls`
- Sirve el frontend desde `./web`
- Lee cámaras desde `./cameras.json` si existe; si no, auto-detecta

Abre **http://localhost:8080/** — vas a ver un selector de cámara y botones
Start / Stop / Cambiar cámara / LIVE.

## Cómo se elige/cambia la cámara fácilmente

1. **Auto-detección** (cero config): en Linux busca `/dev/video*` — normalmente
   la webcam integrada de la laptop es `/dev/video0`. En macOS/Windows deja
   entradas por defecto razonables (índice 0 / "Integrated Camera").
2. **Config explícita** (recomendado para producción): crea `cameras.json`
   en la raíz del proyecto:

```json
[
  { "id": "laptop", "name": "Cámara laptop", "device": "/dev/video0", "platform": "linux" },
  { "id": "usb1",   "name": "Webcam USB",    "device": "/dev/video2", "platform": "linux" }
]
```

En macOS usa el índice que te da `ffmpeg -f avfoundation -list_devices true -i ""`.
En Windows usa el nombre exacto que te da
`ffmpeg -list_devices true -f dshow -i dummy`.

3. Con el stream corriendo, `POST /api/stream/switch` con el `camera_id`
   nuevo apaga ffmpeg y lo vuelve a arrancar contra la otra cámara,
   manteniendo la misma config (segmentos/DVR) — sin reiniciar el server.

## API

| Método | Ruta                  | Body                                    | Qué hace |
|--------|-----------------------|------------------------------------------|----------|
| GET    | /api/cameras          | -                                        | lista cámaras disponibles |
| POST   | /api/stream/start     | `{"camera_id":"cam0"}`                   | arranca captura+HLS |
| POST   | /api/stream/stop      | -                                        | detiene ffmpeg limpio |
| POST   | /api/stream/switch    | `{"camera_id":"cam1"}`                   | cambia de cámara en caliente |
| GET    | /api/stream/status    | -                                        | estado (running/stopped/error) |
| GET    | /hls/playlist.m3u8    | -                                        | playlist HLS en vivo |
| GET    | /hls/segmentNNNN.ts   | -                                        | segmentos de video |

`config` opcional al hacer `start`:
```json
{"camera_id":"cam0","config":{"segment_seconds":4,"dvr_window":450,"record":false}}
```

## Qué SÍ valida este build

- El flujo completo: cámara real → ffmpeg (H.264/AAC) → segmentos `.ts` →
  `playlist.m3u8` → reproducción HLS en el navegador.
- Buffer circular real: con `dvr_window=450` y `segment_seconds=4` sólo se
  conservan ~30 minutos de segmentos; los viejos se borran solos
  (`hls_flags delete_segments`).
- Cambio de cámara en caliente sin reiniciar el servidor.
- Separación por capas: podés reemplazar `infrastructure/ffmpeg` por otra
  cosa sin tocar `application/capture` ni el dominio.

## Qué falta para producción (no incluido en este build de validación)

- Grabación VOD paralela (persistir todos los segmentos aparte del DVR).
- Autenticación, múltiples streams simultáneos, métricas/observabilidad.
- Bitrate adaptativo / múltiples resoluciones.
- Almacenamiento distribuido (S3/MinIO) en vez de disco local.

## Troubleshooting

- **"Cannot open video device"**: revisá `data/hls/ffmpeg.log` — casi
  siempre es que el `device` en `cameras.json` no coincide con tu cámara real,
  o que otra app (Zoom, Meet, etc.) ya la tiene abierta.
- **El video no carga en el navegador**: esperá 2-3 segundos después de
  Start (ffmpeg necesita escribir al menos un par de segmentos antes de que
  el playlist sea reproducible).
- **Permisos de cámara en Linux**: tu usuario debe estar en el grupo `video`
  (`sudo usermod -aG video $USER`, luego reloguear).
