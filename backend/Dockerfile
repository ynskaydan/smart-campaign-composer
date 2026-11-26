# One image per Go command. Build arg CMD selects the command:
# api, worker, mockprovider, seed.

FROM golang:1.27.4-alpine3.24 AS build
ENV CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .

# Test image for test-go and make vuln. Runs as non-root.
FROM build AS test
ENV HOME=/tmp GOCACHE=/tmp/go-cache
RUN chown -R nobody:nobody /go /src
USER nobody

FROM build AS compile
ARG CMD
RUN test -n "$CMD" && go build -trimpath -o /out/app ./cmd/${CMD}

FROM alpine:3.24.4 AS runtime
COPY --from=compile /out/app /usr/local/bin/app
USER nobody
ENTRYPOINT ["/usr/local/bin/app"]
