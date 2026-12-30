FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d AS go
FROM --platform=$BUILDPLATFORM node:26.15.1-alpine@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33
RUN apk upgrade --no-cache && apk add --no-cache \
    bash ca-certificates gcc git musl-dev python3
COPY --from=go /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH GOPATH=/go
RUN --mount=type=cache,target=/root/.npm npm install --global npm@12.2.3 --no-audit --no-fund
RUN go version && node --version && git --version && gcc --version && python3 --version
