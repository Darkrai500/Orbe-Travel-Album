# syntax=docker/dockerfile:1

# =============================================================================
# Orbe — imagen multi-stage
#
# Orbe necesita CGO por dos dependencias:
#   - github.com/chai2010/webp  → enlaza dinámicamente la libwebp del SISTEMA.
#       BUILD:   libwebp-dev   ·   RUNTIME: libwebp7 (.so compartida)
#   - github.com/jdeng/goheif   → vendoriza libde265 + dav1d (C y C++) y los
#       compila desde fuente. BUILD: toolchain C/C++ (build-essential).
#       No necesita ninguna librería de sistema en runtime.
#
# Por eso el builder lleva build-essential + pkg-config + libwebp-dev y el
# runtime (debian slim) solo arrastra la .so de libwebp + certificados.
# =============================================================================

# -----------------------------------------------------------------------------
# Stage 1: builder
# -----------------------------------------------------------------------------
FROM golang:1.25-bookworm AS builder

# Toolchain C/C++ (goheif compila libde265 + dav1d) y libwebp de desarrollo
# (chai2010/webp enlaza la .so del sistema). pkg-config localiza libwebp.
RUN apt-get update && apt-get install -y --no-install-recommends \
        build-essential \
        pkg-config \
        libwebp-dev \
    && rm -rf /var/lib/apt/lists/*

ENV CGO_ENABLED=1

WORKDIR /src

# Capa cacheable de dependencias: solo se invalida si cambian go.mod / go.sum.
COPY go.mod go.sum ./
RUN go mod download

# Resto del código (incluye web/ y assets/, embebidos en el binario server vía go:embed).
COPY . .

# Binarios obligatorios. -s -w descarta la tabla de símbolos y el DWARF (binario más liviano).
RUN go build -ldflags "-s -w" -o /out/server  ./cmd/server \
 && go build -ldflags "-s -w" -o /out/ingest  ./cmd/ingest

# Binario opcional (cmd/migrate): se está creando en paralelo (importación
# puntual SQLite→Postgres). Best-effort: si el paquete aún no existe, NO rompemos
# la imagen. Cuando exista, este RUN lo compilará en /out/migrate.
RUN if [ -d ./cmd/migrate ]; then \
        go build -ldflags "-s -w" -o /out/migrate ./cmd/migrate ; \
    else \
        echo "cmd/migrate aún no existe: se omite (best-effort)" ; \
    fi

# -----------------------------------------------------------------------------
# Stage 2: runtime
# -----------------------------------------------------------------------------
FROM debian:bookworm-slim AS runtime

# libwebp7  → .so que reclama chai2010/webp en runtime.
# ca-certificates → TLS hacia Nominatim / Google Drive.
# wget → usado por el HEALTHCHECK (debian-slim no lo trae de serie).
RUN apt-get update && apt-get install -y --no-install-recommends \
        libwebp7 \
        ca-certificates \
        wget \
    && rm -rf /var/lib/apt/lists/*

# Usuario no-root.
RUN useradd --system --uid 10001 --create-home --home-dir /home/orbe orbe

WORKDIR /app

# Binarios desde el builder. Copiamos /out completo: arrastra server, ingest y
# (si se compiló) migrate, sin que falle por la ausencia de este último.
COPY --from=builder /out/ /app/

# Directorio de derivados de imagen (volumen montado en compose), propiedad del usuario.
RUN mkdir -p /data/images && chown -R orbe:orbe /data /app

USER orbe

EXPOSE 8080

# Defaults internos del contenedor; el DSN de Postgres y el resto llegan por compose/.env.
ENV ORBE_IMAGES_DIR=/data/images \
    ORBE_ADDR=:8080

# Healthcheck: /api/auth/status existe en el server multiusuario y responde sin
# autenticación (devuelve el estado de sesión). Si el server no atiende, falla.
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD wget -qO- http://localhost:8080/api/auth/status >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/app/server"]
