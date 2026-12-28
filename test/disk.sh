# A database that writes to its disk without a rest, and waits for the disk each time,
# next to a connection that takes random values. Moves money between accounts, so that
# what was written is whole only if every sum is the same.
load() { while :; do dd if=/dev/zero of="$1/load" bs=1M count=32 conv=fsync 2>/dev/null; done; }
ask() { n=0; while :; do one $n; n=$((n + 1)); done; }
if command -v postgres >/dev/null; then
  POSTGRES_PASSWORD=x docker-entrypoint.sh postgres >/dev/null 2>&1 &
  until pg_isready -q -h 127.0.0.1 -U postgres; do sleep 1; done
  export PGPASSWORD=x PGHOST=127.0.0.1 PGUSER=postgres
  pgbench -q -i -s 2 >/dev/null 2>&1
  pgbench -n -c 8 -T 9999 >/dev/null 2>&1 &
  load /var/lib/postgresql &
  one() {
    echo "select 'main.begins '||floor(extract(epoch from clock_timestamp()) * 1000)||' $1';"
    echo "select 'main.uuid '||gen_random_uuid()||E' $1\\nmain.random '||random()||' $1' from pg_sleep(0.005);"
    [ $(($1 % 50)) != 0 ] || echo "select 'main.data '||case when (select sum(abalance) from pgbench_accounts) = (select sum(bbalance) from pgbench_branches) then 'whole' else 'BROKEN' end||' $1';"
  }
  ask | psql -At >>/tmp/ticks
else
  MYSQL_ALLOW_EMPTY_PASSWORD=1 docker-entrypoint.sh mysqld >/dev/null 2>&1 &
  sql() { mysql -h127.0.0.1 -uroot -NB --unbuffered "$@"; }
  until sql -e 'select 1' >/dev/null 2>&1; do sleep 1; done
  sql -e "create database b; create table b.a (id int primary key, n bigint not null); insert into b.a values (0,0),(1,0),(2,0),(3,0),(4,0),(5,0),(6,0),(7,0)"
  for i in 0 2 4 6; do
    while :; do echo "start transaction; update b.a set n = n - 7 where id = $i; update b.a set n = n + 7 where id = $((i + 1)); commit;"; done | sql >/dev/null 2>&1 &
  done
  load /var/lib/mysql-files &
  one() {
    echo "select concat('main.begins ', floor(unix_timestamp(sysdate(3)) * 1000), ' $1');"
    echo "select concat('main.bytes ', hex(random_bytes(16)), ' $1'); select concat('main.rand ', rand(), '-', rand(), ' $1'); do sleep(0.005);"
    [ $(($1 % 50)) != 0 ] || echo "select concat('main.data ', if(sum(n) = 0, 'whole', 'BROKEN'), ' $1') from b.a;"
  }
  ask | sql >>/tmp/ticks
fi
