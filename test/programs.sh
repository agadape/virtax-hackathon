# Keeps the program of this image busy that makes random values of its own.
has() { command -v "$1" >/dev/null; }
quick() { sed "s/^/1.$1 /" >>/tmp/ticks; }
if has c-random; then
  exec c-random ticks
elif has cpp-twister; then
  exec cpp-twister
elif has java; then
  exec java -Xmx${HEAP:-200m} $JAVA -cp / Random ticks
elif has dotnet; then
  exec dotnet /app/random.dll ticks
elif has go-random; then
  exec go-random ticks
elif has rust-random; then
  exec rust-random ticks
elif has redis-server || has valkey-server; then
  name=$(has valkey-server && echo valkey || echo redis)
  $name-server --save '' >/dev/null &
  sleep 2; $name-cli -r -1 acl genpass | quick password
elif has nginx; then
  printf 'server { listen 80; keepalive_requests 100000; location / { return 200 "$request_id\\n"; } }\n' >/etc/nginx/conf.d/default.conf
  nginx 2>/dev/null
  if has perl; then # its curl brings what the agent does not know
    while :; do perl -MIO::Socket::INET -e 'my $s = IO::Socket::INET->new("127.0.0.1:80"); for (1 .. 1000) { print $s "GET / HTTP/1.1\r\nHost: a\r\n\r\n"; while (<$s>) { print and last if /^[0-9a-f]{32}$/ } }'; done
  else
    while :; do curl -sf 'http://127.0.0.1/[1-100000]'; done
  fi | quick request_id
elif has postgres; then
  POSTGRES_PASSWORD=x docker-entrypoint.sh postgres >/dev/null 2>&1 &
  until pg_isready -q -h 127.0.0.1 -U postgres; do sleep 1; done
  while :; do echo "select '1.random '||random()||E'\\n1.uuid '||gen_random_uuid() from generate_series(1,100); select '1.data whole' from pg_sleep(0.005);"; done | PGPASSWORD=x psql -h 127.0.0.1 -U postgres -At >>/tmp/ticks
elif has mysqld || has mariadbd; then
  client=$(has mariadb && echo mariadb || echo mysql)
  MYSQL_ALLOW_EMPTY_PASSWORD=1 MARIADB_ALLOW_EMPTY_ROOT_PASSWORD=1 docker-entrypoint.sh ${client}d >/dev/null 2>&1 &
  until $client -h127.0.0.1 -uroot -e 'select 1' >/dev/null 2>&1; do sleep 1; done
  while :; do echo "select concat('1.rand ',rand(),'-',rand()); select concat('1.bytes ',hex(random_bytes(16)));"; done | $client -h127.0.0.1 -uroot -NB >>/tmp/ticks
elif has python; then
  exec python -c '
import sqlite3
base, ticks = sqlite3.connect("/tmp/base"), open("/tmp/ticks", "a", buffering=1)
base.execute("create table t (id text primary key default (lower(hex(randomblob(16)))), n int)")
while True:
    for n in range(100): base.execute("insert into t (n) values (?)", (n,))
    for (id,) in base.execute("select id from t"): ticks.write(f"1.randomblob {id}\n")
    base.execute("delete from t"); base.commit()
    ticks.write("1.data whole\n" if base.execute("pragma integrity_check").fetchone() == ("ok",) else "1.data broken\n")'
fi
