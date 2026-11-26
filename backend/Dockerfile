# One image per Go command. Build arg CMD selects the command:
# api, worker, mockprovider, seed.

FROM golang:1.27.4-alpine3.24 AS build
ENV CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .

FROM build AS compile
ARG CMD
RUN test -n "$CMD" && go build -trimpath -o /out/app ./cmd/${CMD}

FROM alpine:3.24 AS runtime
COPY --from=compile /out/app /usr/local/bin/app
USER nobody
ENTRYPOINT ["/usr/local/bin/app"]
