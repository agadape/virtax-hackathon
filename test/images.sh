# Builds images of the test programs in Rust and in Java, and puts them into the
# registry of this machine's cluster.
# usage: images.sh <rust-alpine|rust-debian|rust-old|java-<tag of eclipse-temurin>>...
set -eu
cd "$(dirname "$0")"
for name in "$@"; do
  case $name in
    rust-alpine) with=(rust=rust:1-alpine base=alpine:3.23) ;;
    rust-debian) with=(rust=rust:1-slim-trixie base=debian:trixie-slim) ;;
    rust-old) with=(rust=rust:1.68-alpine base=alpine:3.17 manifest=old.toml) ;;
    java-*) with=("java=${name#java-}") ;;
  esac
  given=(); for w in "${with[@]}"; do given+=(--build-arg "$w"); done
  docker build --progress plain "${given[@]}" -t "localhost:5000/$name:1" -f "${name%%-*}.Dockerfile" .
  [ -n "${LOCAL:-}" ] || docker push -q "localhost:5000/$name:1" # without a cluster there is no registry
done
