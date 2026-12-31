# What copies of programs have in common

[Back to the README](../README.md)

## What copies of 21 programs have in common

`forkaudit check` starts a machine, copies it three times, starts another afresh, and asks each of them for new values. A value is copied when it was made after the snapshot and still came out in more than one machine. These are the images as they are published, some with a small configuration (all of it is in [popular.js](../cli/popular.js)), in [this run](https://github.com/agadape/virtax-hackathon/actions/runs/52864992572):

| Program | What was asked for | virtax alone | with forkaudit | The agent's report |
|---|---|---|---|---|
| Redis 8 | password from `ACL GENPASS` | **copied** | its own | `protected` |
| Valkey 9 | password from `ACL GENPASS` | **copied** | its own | `protected` |
| Directus 11 | refresh token of a login | **copied** | its own | `partial`: did not find libvips's Mersenne Twister, if there is one yet |
| Etherpad | author token, socket.io session | **copied** | its own | `partial`: does not know esbuild |
| Uptime Kuma 2 | socket.io session | **copied** | its own | `protected` |
| Node-RED | flow id | **copied** | its own | `partial`: may keep random bytes in a variable `Uo`, which it does not know. In some runs it did not see that |
| PostgreSQL 18 | `gen_random_uuid()`, `gen_random_bytes()`, `random()` on a connection open since before | **copied** | its own | `protected` |
| MySQL 8.4 | `RANDOM_BYTES()`, `RAND()` | **copied** | its own | `protected` |
| MariaDB 11 | `RANDOM_BYTES()` | **copied** | its own | `protected` |
| Tomcat 9 and 11 | session id | **copied** | its own | `protected` |
| SurrealDB | `rand::string()`, `rand()` | **copied** | its own | `partial`: Rust's `fastrand` and `SmallRng` are not repaired |
| Vector | `random_bytes()`, `uuid_v4()` | **copied** | its own | `partial`: Rust's `fastrand` and `SmallRng` are not repaired |
| nginx | `$request_id` | **copied** | its own | `protected` |
| RabbitMQ 4 | `crypto:strong_rand_bytes` through `rabbitmqctl eval` | **copied** | its own | `partial`: Erlang's `rand` is not repaired |
| MongoDB 8 | session id | **copied** | does not run | `refused`: does not know MongoDB's `SecureRandom` |
| Jupyter | kernel id | its own | its own | `protected` |
| Caddy, HAProxy, Gitea, Grafana, phpMyAdmin | request or session id | its own | its own | `partial`: Go's `rand.NewPCG` (Caddy, Grafana) is not repaired; does not know HAProxy's own code, nor some libraries in Gitea and phpMyAdmin |

Not all of these are secrets. nginx's request id and the results of `RAND()` and `random()` were never meant to be. A new connection to PostgreSQL is a new process that starts afresh, so only open ones are affected.

**"Its own" is said only of the value that was asked for.** 9 of the 21 programs are `protected`: all that the agent found in them was repaired. 11 are `partial`: they run, but something else in them takes randomness, and copies may still have that in common. The agent names it, and with `strict` such a copy does not run. MongoDB is `refused`, unless it [starts anew](#started-anew-in-each-copy). [More on the three states](how.md#when-it-does-not-know).

Languages and libraries, in [this run](https://github.com/agadape/virtax-hackathon/actions/runs/52864991368):

| | virtax alone | with forkaudit |
|---|---|---|
| Node 20, 22, 24, 26: `randomBytes`, `randomUUID`, `randomInt`, `getRandomValues`, new EC keys, `Math.random` | **copied** | its own |
| nanoid 3, 5 and 6, uuid 8, 11 and 14, uid, socket.io | **copied** | its own |
| Python 3.12, 3.14: `ssl.RAND_bytes`, `random` | **copied** | its own |
| Python: `secrets`, `uuid.uuid4`; Go: `crypto/rand` | its own | its own |
| C: `random()`, `rand()`, `lrand48()`, with glibc and with musl | **copied** | its own |
| Go: `math/rand`, `math/rand/v2`, and a generator of its own with `rand.New(rand.NewSource(...))` | **copied** | its own |
| C++: `std::mt19937` and `std::mt19937_64`, compiled with GCC | **copied** | its own |
| Ruby 3.4, 4.0: `rand`, `Random.new`, `OpenSSL::Random` | **copied** | its own |
| PHP 8.4: `mt_rand`, `Random\Engine\Mt19937`, `lcg_value()` | **copied** | its own |
| Chromium 143 and 160, as Playwright and Puppeteer bring it: `Math.random` in a page and in a worker | **copied** | its own |
| The same: new AES and EC keys of a page, and in 160 also `randomUUID` and `getRandomValues` | **copied** on AMD, its own on Intel | its own |
| Ruby: `SecureRandom`; PHP: `random_bytes`, `Random\Randomizer` | its own | its own |
| Rust: `rand` 0.7 to 0.10, both `rand::rng()` and generators of its own, such as `StdRng` | **copied** | its own |
| Rust: `uuid`, `ring`, `aws-lc-rs` | its own | its own |
| Rust: `fastrand`, `SmallRng` | **copied** | **copied**, with a warning |
| Java 8, 11, 17, 21, 25: `SecureRandom` as `SHA1PRNG`, and as `DRBG` since 11 | **copied** | its own |
| Java: `new SecureRandom()`, `UUID.randomUUID()` | its own | its own |
| Java: `Random`, `Math.random()`, `ThreadLocalRandom`, `SplittableRandom` | **copied** | its own |
| .NET 8 and 10: `RandomNumberGenerator`, new EC keys | **copied** | its own |
| .NET: `Guid.NewGuid()` | its own | its own |
| .NET: `new Random()`, `Random.Shared` | **copied** | **copied**, with a warning |
| Bun 1.5.0: `randomUUID`, `randomInt`, `getRandomValues` | **copied** | its own |
| Bun 1.5.0: `randomBytes`, new EC keys | **copied** on AMD, its own on Intel | its own |
| Bun 1.5.0: `Math.random` | **copied** | **copied**, with a warning |
| Bun 1.4.5: `randomUUID`, `randomInt`, `getRandomValues`, `Math.random` | **copied** | does not run |

## Started anew in each copy

If a program may lose what it has in memory, it can be [started anew](../README.md#when-it-cannot-repair) in each copy whenever the agent cannot repair all of it. `forkaudit check --restart` compares copies in this way. In the same run as above:

| | virtax alone | with forkaudit |
|---|---|---|
| Deno: `randomBytes`, `randomUUID`, `randomInt`, `getRandomValues`, new EC keys, `Math.random` | **copied** | its own |
| MongoDB 8: session id | **copied** | its own |
| .NET 10: `RandomNumberGenerator`, new EC keys, `new Random()`, `Random.Shared` | **copied** | its own |

## What the agent says of 42 popular images

Here nothing was compared: a machine was made of each image as it is published, copied after 75 seconds, and the agent was asked what it found, in [this run](https://github.com/agadape/virtax-hackathon/actions/runs/52864992944). All of them went on running, in the source and in the copies that may run, and no repair failed.

| | |
|---|---|
| `protected`: 12 | Prometheus, Vault, Consul, NATS, the Docker registry, Elasticsearch, OpenSearch, Jenkins, Neo4j, Metabase, Ghost, code-server |
| `partial`: 27, of these | |
| - a generator that has [nothing to prove itself with](limits.md#what-it-leaves-and-why) | Traefik, AdGuard Home, Ollama, CockroachDB (Go's `rand.NewPCG`); Qdrant, Meilisearch, InfluxDB 2, ClickHouse, Vaultwarden, headless Chromium (Rust's `fastrand` or `SmallRng`); Elixir, Livebook (Erlang's `rand`); ASP.NET (.NET's `Random`) |
| - a library, or code of the program's own, that takes randomness and that the agent does not know | httpd, WordPress and Nextcloud (`libapr`), Cassandra, Kafka, Keycloak, memcached, Mosquitto, OpenResty, SearXNG, Perl, R, Julia, and n8n, for two variables that may keep random bytes |
| `refused`: 3 | Deno, Home Assistant (GnuTLS), Chromium of Alpine Linux (Mbed TLS) |

This is where I found the two worst faults of 1.3.0's forerunners: the one that killed [programs in .NET](limits.md#the-older-images), and one that took other things for what Go's `Read` had left of a number, in seven well-known programs in Go. The answers are in [`survey.jsonl`](../evidence/survey.jsonl).
