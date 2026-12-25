ARG java=25-jre-alpine
FROM eclipse-temurin:17-jdk AS build
COPY Random.java /
RUN javac --release 8 /Random.java
FROM eclipse-temurin:$java
COPY --from=build /*.class /
CMD ["sh", "-c", "mkfifo /tmp/values; exec java -cp / Random"]
