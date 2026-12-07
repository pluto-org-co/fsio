#!/bin/sh

go get -u github.com/charlievieth/fastwalk@latest
go get -u github.com/gabriel-vasile/mimetype@latest
go get -u github.com/klauspost/compress@latest
go get -u github.com/klauspost/pgzip@latest
go get -u github.com/minio/minio-go/v7@latest
go get -u github.com/stretchr/testify@latest
go get -u github.com/testcontainers/testcontainers-go@latest
go get -u github.com/testcontainers/testcontainers-go/modules/minio@latest
go get -u github.com/urfave/cli/v3@latest
go get -u golang.org/x/exp@latest
go get -u golang.org/x/oauth2@latest
go get -u google.golang.org/api@latest
go get -u gopkg.in/yaml.v3@latest

go mod tidy

go generate ./...
