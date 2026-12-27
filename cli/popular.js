// Programs that people run as they are: how each starts in a machine, and how to
// ask it for values that it makes itself. Every answer is JSON with a name for each.
const js = (code) => `node -e '${code}'`;
const say = (name, value) => `v="${value}"; [ -n "$v" ] && printf '{"${name}":"%s"}' "$v"`;
const sql = "json_build_object('gen_random_uuid', gen_random_uuid(), 'gen_random_bytes', encode(gen_random_bytes(16), 'hex'), 'random', random())";
const mysql = "select json_object('random_bytes', hex(random_bytes(16)), 'rand', concat(rand(), '-', rand()), 'uuid', uuid())";
// The first message of socket.io's transport has the id of the new session.
const session = (port) => `JSON.parse((await (await fetch("http://127.0.0.1:${port}/socket.io/?EIO=4&transport=polling")).text()).slice(1)).sid`;

export const popular = [
  {
    // Copies of a connection that is open go on alike, a new connection starts afresh.
    image: /(^|\/)postgres(:|@|$)/, env: { POSTGRES_HOST_AUTH_METHOD: "trust" },
    command: `(until pg_isready -q -h 127.0.0.1 -U postgres; do sleep 1; done; psql -h 127.0.0.1 -U postgres -qc 'create extension if not exists pgcrypto'; mkfifo /tmp/in; exec psql -h 127.0.0.1 -U postgres -At <>/tmp/in) & exec docker-entrypoint.sh postgres`,
    ask: `[ -p /tmp/in ] || exit 1; o=/tmp/$(cat /proc/sys/kernel/random/uuid); q="select ${sql}"; echo "$q \\g $o" >/tmp/in; until [ -s $o ]; do sleep 0.1; done; printf '{"open connection":%s,"new connection":%s}' "$(cat $o)" "$(psql -h 127.0.0.1 -U postgres -Atc "$q")"`,
  },
  { image: /(^|\/)mysql(:|@|$)/, env: { MYSQL_ALLOW_EMPTY_PASSWORD: "1" }, ask: `mysql -h127.0.0.1 -uroot -NBe "${mysql}"` },
  {
    image: /(^|\/)mariadb(:|@|$)/, env: { MARIADB_ALLOW_EMPTY_ROOT_PASSWORD: "1" },
    command: "install -d -o mysql /run/mysqld; exec docker-entrypoint.sh mariadbd", // a machine's /run is empty
    ask: `mariadb -h127.0.0.1 -uroot -NBe "${mysql}"`,
  },
  { image: /(^|\/)redis(:|@|$)/, ask: say("new password", "$(redis-cli acl genpass)") },
  { image: /(^|\/)valkey(:|@|$)/, ask: say("new password", "$(valkey-cli acl genpass)") },
  {
    image: /(^|\/)mongo(:|@|$)/,
    ask: `mongosh --quiet --eval 'JSON.stringify({ "session": db.adminCommand({ startSession: 1 }).id.id.toString("hex") })'`,
  },
  {
    image: /(^|\/)nginx(:|@|$)/,
    command: `echo 'server { listen 80; location / { return 200 "{\\"request id\\":\\"$request_id\\"}"; } }' >/etc/nginx/conf.d/default.conf; exec nginx -g 'daemon off;'`,
    ask: "curl -sf http://127.0.0.1/",
  },
  {
    image: /(^|\/)haproxy(:|@|$)/,
    command: `printf '%s\\n' 'defaults' 'mode http' 'timeout client 5s' 'timeout server 5s' 'timeout connect 5s' 'frontend f' 'bind :8080' 'http-request return status 200 content-type application/json lf-string {\\"uuid\\":\\"%[uuid()]\\"}' >/tmp/haproxy.cfg; exec haproxy -W -db -f /tmp/haproxy.cfg`,
    ask: "wget -qO- http://127.0.0.1:8080/",
  },
  {
    image: /(^|\/)caddy(:|@|$)/,
    command: `printf '%s\\n' ':8080 {' 'respond "{http.request.uuid}"' '}' >/tmp/Caddyfile; exec caddy run --adapter caddyfile --config /tmp/Caddyfile`,
    ask: say("request uuid", "$(wget -qO- http://127.0.0.1:8080/)"),
  },
  {
    image: /(^|\/)rabbitmq(:|@|$)/, env: { RABBITMQ_NODENAME: "rabbit@localhost" },
    // Asked before the server has made its cookie, rabbitmqctl makes one that the server cannot read.
    ask: `[ -s /var/lib/rabbitmq/.erlang.cookie ] || exit 1; export HOME=/var/lib/rabbitmq RABBITMQ_NODENAME=rabbit@localhost PATH=/opt/rabbitmq/sbin:/opt/erlang/bin:$PATH; v=$(rabbitmqctl -q eval 'binary_to_list(binary:encode_hex(crypto:strong_rand_bytes(16))).' | tr -d '\\n "') && ${say("strong random bytes", "$v")}`,
  },
  { image: /uptime-kuma(:|@|$)/, env: { UPTIME_KUMA_DB_TYPE: "sqlite" }, ask: js(`(async () => console.log(JSON.stringify({ "socket.io session": ${session(3001)} })))()`) },
  {
    image: /etherpad(:|@|$)/,
    ask: js(`fetch("http://127.0.0.1:9001/p/test").then(async (a) => console.log(JSON.stringify({ ...Object.fromEntries(a.headers.getSetCookie().map((c) => ["cookie " + c.split("=")[0], c.split(/[=;]/)[1].replace(/%../g, "")])), "socket.io session": ${session(9001)} })))`),
  },
  {
    image: /node-red(:|@|$)/,
    ask: js(`fetch("http://127.0.0.1:1880/flow", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ label: "x", nodes: [] }) }).then(async (a) => console.log(JSON.stringify({ "flow id": (await a.json()).id })))`),
  },
  {
    image: /(^|\/)directus(:|@|$)/, env: { SECRET: "x", ADMIN_EMAIL: "a@example.com", ADMIN_PASSWORD: "test-only", DB_CLIENT: "sqlite3", DB_FILENAME: "/directus/database/data.db" },
    ask: js(`fetch("http://127.0.0.1:8055/auth/login", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ email: "a@example.com", password: "test-only" }) }).then(async (a) => console.log(JSON.stringify({ "refresh token": (await a.json()).data.refresh_token })))`),
  },
  {
    image: /(^|\/)grafana(:|@|$)/,
    ask: `c=$(wget -qSO- --header 'Content-Type: application/json' --post-data '{"user":"admin","password":"admin"}' http://127.0.0.1:3000/login 2>&1 | sed -n 's/.*grafana_session=\\([^;]*\\).*/\\1/p') && ${say("login session", "$c")}`,
  },
  {
    image: /(^|\/)gitea(:|@|$)/, env: { GITEA__security__INSTALL_LOCK: "true" },
    ask: `c=$(curl -sI http://127.0.0.1:3000/user/login | sed -n 's/.*i_like_gitea=\\([^;]*\\).*/\\1/p') && ${say("session", "$c")}`,
  },
  {
    image: /(^|\/)tomcat(:|@|$)/,
    command: `mkdir -p $CATALINA_HOME/webapps/ROOT; echo '<%= session.getId() %>' >$CATALINA_HOME/webapps/ROOT/index.jsp; exec catalina.sh run`,
    ask: say("session", "$(curl -sf http://127.0.0.1:8080/ || wget -qO- http://127.0.0.1:8080/)"),
  },
  {
    image: /(^|\/)surrealdb(:|@|$)/, command: "exec /surreal start --unauthenticated memory",
    ask: `wget -qO- --header 'Accept: application/json' --header 'surreal-ns: x' --header 'surreal-db: x' --post-data 'DEFINE NAMESPACE IF NOT EXISTS x; USE NS x; DEFINE DATABASE IF NOT EXISTS x; RETURN { "rand::string": rand::string(20), "rand::uuid": <string> rand::uuid(), "rand": rand() };' http://127.0.0.1:8000/sql | sed 's/.*"result":\\({[^}]*}\\).*/\\1/' | grep uuid`,
  },
  {
    // What is posted here is the name of the file that its answer goes to.
    image: /(^|\/)vector(:|@|$)/,
    command: `printf '%s\n' 'sources: { in: { type: http_server, address: "127.0.0.1:8080" } }' 'transforms: { values: { type: remap, inputs: [in], source: ".random_bytes = encode_base16(random_bytes(16)); .uuid_v4 = uuid_v4()" } }' 'sinks: { out: { type: file, inputs: [values], path: "/tmp/{{ message }}", encoding: { codec: json, only_fields: [random_bytes, uuid_v4] } } }' >/tmp/vector.yaml; exec vector --config /tmp/vector.yaml`,
    ask: `n=$(cat /proc/sys/kernel/random/uuid); wget -qO- --post-data $n http://127.0.0.1:8080/ && until [ -s /tmp/$n ]; do sleep 0.1; done && cat /tmp/$n`,
  },
  {
    image: /(^|\/)phpmyadmin(:|@|$)/,
    ask: `c=$(curl -sI http://127.0.0.1/ | sed -n 's/.*phpMyAdmin=\\([^;]*\\).*/\\1/p' | head -1) && ${say("session", "$c")}`,
  },
  {
    image: /(^|\/)(base|minimal|scipy)-notebook(:|@|$)/, env: { JUPYTER_TOKEN: "x" },
    ask: `python -c 'import json, urllib.request as u, uuid; print(json.dumps({"kernel id": json.load(u.urlopen(u.Request("http://127.0.0.1:8888/api/sessions?token=x", data=json.dumps({"path": str(uuid.uuid4()), "type": "console", "name": "a", "kernel": {"name": "python3"}}).encode(), headers={"content-type": "application/json", "authorization": "token x"})))["id"]}))'`,
  },
];
