# syntax=docker/dockerfile:1

# ── Build ──────────────────────────────────────────────────────────────────────
FROM golang:1.26-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/onemc ./cmd/onemc

# ── Run ────────────────────────────────────────────────────────────────────────
# Debian slim, not distroless: PDF text extraction needs poppler's pdftotext.
FROM debian:trixie-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates poppler-utils tzdata \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --uid 10001 --no-create-home onemc
COPY --from=build /out/onemc /usr/local/bin/onemc
USER onemc
EXPOSE 8080
ENTRYPOINT ["onemc"]
CMD ["serve"]
