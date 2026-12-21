# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/nfc-attendance-server .

# 內含 CA 憑證、沒有 shell，並以非 root 身分（UID 65532）執行
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/nfc-attendance-server /nfc-attendance-server
EXPOSE 8080
ENTRYPOINT ["/nfc-attendance-server"]
