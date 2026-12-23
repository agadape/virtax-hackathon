ARG NODE
FROM alpine AS build
RUN apk add --no-cache gcc musl-dev
COPY abort.c /
RUN gcc -O1 -fPIC -shared -o /abort.so /abort.c
FROM node:${NODE}
COPY --from=build /abort.so /abort.so
ENV LD_PRELOAD=/abort.so
