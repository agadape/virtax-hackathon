ARG base=debian:trixie-slim
FROM $base AS build
RUN if command -v apk; then apk add -q g++; else apt-get update -qq && apt-get install -yqq g++ >/dev/null; fi
COPY random.cpp twister.cpp /
RUN build="g++ -O2 -s -static-libstdc++ -static-libgcc /random.cpp -o /usr/local/bin" && $build/c-random && $build/twister -DTWISTER
RUN g++ -std=c++17 -O2 -s -pthread -static-libstdc++ -static-libgcc /twister.cpp -o /usr/local/bin/cpp-twister
FROM $base AS random
COPY --from=build /usr/local/bin/c-random /usr/local/bin/twister /usr/local/bin/
CMD ["c-random"]

# Only this, so that programs.sh runs it.
FROM $base AS cpp-twister
COPY --from=build /usr/local/bin/cpp-twister /usr/local/bin/
CMD ["cpp-twister"]

FROM random
