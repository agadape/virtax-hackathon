ARG dotnet=10.0
ARG on=10.0
FROM mcr.microsoft.com/dotnet/sdk:$dotnet AS build
ARG dotnet
COPY dotnet /src
RUN dotnet publish /src -c Release -o /app -p:Version_=$dotnet -p:UseAppHost=false --nologo -v quiet
FROM mcr.microsoft.com/dotnet/runtime:$on
COPY --from=build /app /app
CMD ["sh", "-c", "mkfifo /tmp/values; exec dotnet /app/random.dll"]
