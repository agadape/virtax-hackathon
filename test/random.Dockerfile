ARG base=debian:trixie-slim
FROM $base AS build
RUN if command -v apk; then apk add -q g++; else apt-get update -qq && apt-get install -yqq g++ >/dev/null; fi
COPY random.cpp /
RUN build="g++ -O2 -s -static-libstdc++ -static-libgcc /random.cpp -o /usr/local/bin" && $build/c-random && $build/twister -DTWISTER
FROM $base
COPY --from=build /usr/local/bin/c-random /usr/local/bin/twister /usr/local/bin/
CMD ["c-random"]
