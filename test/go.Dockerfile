ARG go=golang:1.25-alpine
ARG base=alpine:3.23
FROM $go AS build
ARG cgo=0
ARG flags=
COPY random.go /src/main.go
WORKDIR /src
# With C in it, the runtime begins its threads through the C library.
RUN if [ $cgo = 1 ]; then printf 'package main\n\nimport "C"\n' > c.go; fi && printf 'module random\n\ngo 1.22\n' > go.mod
RUN CGO_ENABLED=$cgo go build $flags -o /usr/local/bin/go-random .
FROM $base
COPY --from=build /usr/local/bin/go-random /usr/local/bin/
CMD ["go-random", "ticks"]
