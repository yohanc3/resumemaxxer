FROM golang:1.27-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -o /bin/app ./cmd/job-delegator

FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends texlive-latex-base \
    && apt-get install -y texlive-fonts-recommended lmodern --no-install-recommends \
    && apt-get install -y --no-install-recommends curl ca-certificates xz-utils

RUN curl -fL \
      https://mirrors.ctan.org/systems/texlive/tlnet/archive/fontawesome5.tar.xz \
      -o /tmp/fontawesome5.tar.xz \
    && mkdir -p /usr/local/share/texmf \
    && tar -xJf /tmp/fontawesome5.tar.xz -C /usr/local/share/texmf \
    && mktexlsr \
    && updmap-sys --enable Map=fontawesome5.map \
    && rm /tmp/fontawesome5.tar.xz

RUN for pkg in preprint titlesec enumitem; do \
    curl -fsSL \
      "https://mirrors.ctan.org/systems/texlive/tlnet/archive/${pkg}.tar.xz" \
      -o /tmp/package.tar.xz \
    && tar -xJf /tmp/package.tar.xz -C /usr/local/share/texmf \
      || exit 1; \
      done \
    && mktexlsr \
    && rm /tmp/package.tar.xz

COPY --from=builder --chmod=755 /bin/app /app
ENTRYPOINT ["/app"]
