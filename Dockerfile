FROM node:22-slim AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /sendmemes-web ./cmd/server

FROM scratch
COPY --from=build /sendmemes-web /sendmemes-web
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
ENV ADDR=:8095 DATA_DIR=/data MEDIA_SOURCE=bot
EXPOSE 8095
VOLUME /data
CMD ["/sendmemes-web"]
