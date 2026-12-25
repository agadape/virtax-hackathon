ARG rust=rust:1-alpine
ARG base=alpine:3.23
FROM $rust AS build
ARG manifest=Cargo.toml
RUN if command -v apk >/dev/null; then apk add -q musl-dev; fi
COPY rust /rust
WORKDIR /rust
ENV CARGO_REGISTRIES_CRATES_IO_PROTOCOL=sparse
RUN [ $manifest = Cargo.toml ] || mv $manifest Cargo.toml
RUN cargo build --release && cp target/release/rust-random /usr/local/bin/
RUN if [ $manifest = Cargo.toml ]; then cargo build --release --features play; fi && cp target/release/rust-random /usr/local/bin/rust-play
FROM $base
COPY --from=build /usr/local/bin/rust-random /usr/local/bin/rust-play /usr/local/bin/
CMD ["rust-random"]
