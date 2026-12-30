# Builds images of the test programs in Rust, Go, Java and C#, and puts them into the
# registry of this machine's cluster.
# usage: images.sh <rust-alpine|rust-debian|rust-old|go-cgo|go-pie|go-stripped|go-<version>|java-<tag of eclipse-temurin>|dotnet-<tag of dotnet/runtime>>...
set -eu
cd "$(dirname "$0")"
for name in "$@"; do
  case $name in
    rust-alpine) with=(rust=rust:1-alpine base=alpine:3.23) ;;
    rust-debian) with=(rust=rust:1-slim-trixie base=debian:trixie-slim) ;;
    rust-old) with=(rust=rust:1.68-alpine base=alpine:3.17 manifest=old.toml) ;;
    go-cgo) with=(go=golang:1.25-trixie base=debian:trixie-slim cgo=1) ;;
    go-pie) with=(go=golang:1.26-trixie base=debian:trixie-slim flags=-buildmode=pie) ;;
    go-stripped) with=(go=golang:1.25-alpine flags=-ldflags=-s) ;;
    go-*) with=("go=golang:${name#go-}-alpine") ;;
    java-*) with=("java=${name#java-}") ;;
    dotnet-*) on=${name#dotnet-} with=("dotnet=${on%%-*}" "on=$on") ;;
  esac
  given=(); for w in "${with[@]}"; do given+=(--build-arg "$w"); done
  docker build --progress plain "${given[@]}" -t "localhost:5000/$name:1" -f "${name%%-*}.Dockerfile" .
  [ -n "${LOCAL:-}" ] || docker push -q "localhost:5000/$name:1" # without a cluster there is no registry
done
