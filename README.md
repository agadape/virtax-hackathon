# forkaudit

virtax can copy a running machine in a fraction of a second. Every copy gets the same memory, and with it the same state of each random number generator in it. So copies go on to make the same "random" values: passwords, login tokens, keys. Going back to an earlier point is a copy too: the machine then gives out once more the tokens that it has given to others since.

forkaudit is a guest service for virtax that repairs this in programs as they are, without a change to them. It holds the application still while virtax takes the snapshot, finds the generators in its memory, and gives every copy fresh state before anything of the application runs there. Where it sees something that it cannot repair, it says so, or does not let the copy run. [What it does not see](#what-it-does-not-do) `forkaudit check` finds, by comparing what copies give.

This is one Redis copied into two, one for Alice and one for Bob. Each copy then makes a password of its own with `ACL GENPASS`:

![With virtax alone both copies make the same new password, and Alice reads Bob's data with hers. With forkaudit each copy makes its own, and Bob's Redis refuses Alice.](docs/redis.svg)

That is part of [a run on GitHub](https://github.com/agadape/virtax-hackathon/actions/runs/52118814124), at the speed it had. [Ask two copies yourself](https://forkaudit.vercel.app/ask.html), of Redis, Directus or Tomcat: the page has the answers that real ones gave.

| | virtax alone | with forkaudit |
|---|---|---|
| 21 well-known programs, as they are published | in 15 of them copies gave the same new password, token or id | in none. MongoDB's copies do not run |
| new values from copies on 60 real machines | | 6,267,032, none of them copied |

[The raw answers](evidence/) are here, and `node evidence/verify.mjs` counts them again without the checker.

This is not a bug in virtax. It tells the kernel of each copy that it was copied, and the kernel then takes fresh randomness. But many programs ask the kernel once and go on from memory of their own, and nothing tells them.

## Where to look first

| If you have | |
|---|---|
| a minute | the picture above, [the page where you ask two copies](https://forkaudit.vercel.app/ask.html), and [the table of 21 programs](#what-copies-of-21-programs-have-in-common) |
| five | [how it works](#how-it-works), and [what it does not do](#what-it-does-not-do) |
| ten, most of them waiting | [the whole proof on a runner of GitHub's](#prove-it), without a server, or with a program of your own |
| longer | [`guard.go`](agent/guard.go), then [`generators.go`](agent/generators.go) and [`threads.go`](agent/threads.go), and [how it was tested](#how-it-was-tested) |

## Prove it

**On GitHub, without a server.** Fork this repository, open Actions and allow workflows there, choose `prove` and press "Run workflow". It turns a fresh runner into a virtax cluster of one, does the above, and then compares what copies of five programs give, with virtax alone and with forkaudit. It took 5 to 13 minutes each time, and ends with `PROVEN` or with what was not. [This is what it looks like](https://github.com/agadape/virtax-hackathon/actions/runs/52746341690).

**On a computer of your own**, with Ubuntu 26.04, KVM, 8 GB of memory, 32 GB free on the disk and a user with `sudo` without a password, that you can throw away afterwards, for it installs virtax and changes the network settings. Ubuntu 24.04 does as well, with a kernel of 6.17 or later, such as that of `linux-generic-hwe-24.04`, and Node 22 or later. So does a machine of [boxd](https://boxd.sh) as it comes. The script looks for all of that before it installs anything:

```
git clone https://github.com/agadape/virtax-hackathon && cd virtax-hackathon
./prove.sh
```

**On a program of your own.** Give its image, and nothing else if it is a server. It is then asked at its ports for what a new visitor gets there: the cookies, headers and pages of a site, what a TLS or SSH server chooses for a connection, the salt of MySQL's login, a password that Redis makes up.

```
./prove.sh nextcloud
```

That finds only what a server shows to anyone. For the rest say what to run in it to get a random value. In the `prove` workflow there is a field for each.

```
./prove.sh node:24-alpine \
  --command "exec node -e 'require(\"http\").createServer((q, a) => a.end(crypto.randomUUID())).listen(3000)'" \
  --ask "wget -qO- 127.0.0.1:3000"
```

If you have a cluster with forkaudit in it already, set `VIRTAX_API` and `VIRTAX_API_KEY`, and `prove.sh` uses that one.

## What copies of 21 programs have in common

`forkaudit check` starts a machine, copies it three times, starts another afresh, and asks each of them for new values. A value is copied when it was made after the snapshot and still came out in more than one machine. These are the images as they are published, some with a small configuration (all of it is in [popular.js](cli/popular.js)), in [this run](https://github.com/agadape/virtax-hackathon/actions/runs/52746341622):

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

**"Its own" is said only of the value that was asked for.** 9 of the 21 programs are `protected`: all that the agent found in them was repaired. 11 are `partial`: they run, but something else in them takes randomness, and copies may still have that in common. The agent names it, and with `strict` such a copy does not run. MongoDB is `refused`. [More on the three states](#when-it-does-not-know).

Languages and libraries, in [this run](https://github.com/agadape/virtax-hackathon/actions/runs/52746341791):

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

### What the agent says of 42 popular images

Here nothing was compared: a machine was made of each image as it is published, copied after 75 seconds, and the agent was asked what it found, in [this run](https://github.com/agadape/virtax-hackathon/actions/runs/52746341748). All of them went on running, in the source and in the copies that may run, and no repair failed.

| | |
|---|---|
| `protected`: 12 | Prometheus, Vault, Consul, NATS, the Docker registry, Elasticsearch, OpenSearch, Jenkins, Neo4j, Metabase, Ghost, code-server |
| `partial`: 27, of these | |
| - a generator that has [nothing to prove itself with](#what-it-leaves-and-why) | Traefik, AdGuard Home, Ollama, CockroachDB (Go's `rand.NewPCG`); Qdrant, Meilisearch, InfluxDB 2, ClickHouse, Vaultwarden, headless Chromium (Rust's `fastrand` or `SmallRng`); Elixir, Livebook (Erlang's `rand`); ASP.NET (.NET's `Random`) |
| - a library, or code of the program's own, that takes randomness and that the agent does not know | httpd, WordPress and Nextcloud (`libapr`), Cassandra, Kafka, Keycloak, memcached, Mosquitto, OpenResty, SearXNG, Perl, R, Julia, and n8n, for two variables that may keep random bytes |
| `refused`: 3 | Deno, Home Assistant (GnuTLS), Chromium of Alpine Linux (Mbed TLS) |

This is where I found the two worst faults of 1.3.0's forerunners: the one that killed [programs in .NET](#use-it-in-a-cluster), and one that took other things for what Go's `Read` had left of a number, in seven well-known programs in Go. The answers are in [`survey.jsonl`](evidence/survey.jsonl).

## How it works

The agent is one static Go program with no dependencies, which virtax runs beside the application as a guest service. virtax calls it at three moments.

**Before the snapshot** (`before-capture`):

1. It freezes the application with the cgroup freezer. Without that, the application ran on for a moment in every copy before any repair could reach it, and used what was copied.
2. It reads the application's memory and finds the generators, each by facts that hold only for it. It needs no debug symbols.
3. It looks where every thread stands. If one is in the middle of using a generator, or of making a key, the agent lets the application go on for half a millisecond and tries again.

The snapshot is taken while the application is frozen, so in every copy it wakes up frozen too.

**In each copy** (`after-start-from-point`), before the application runs:

1. It waits until the kernel has logged that it reseeded for this copy. Fresh state from a kernel that was copied itself would be worth nothing.
2. It checks that each generator is still what was found there, and repairs it.
3. It lets the application go on.

**In the source** it lets the application go on as soon as the snapshot is taken. virtax calls no hook then, but it counts in a page of the machine's memory how often it stopped the machine and let it go on, for the kernel to read. The agent reads the same page. In a copy the count is as it was, and the machine's generation id is another, so neither can take itself for the other. A plain `vx machine capture` is all it needs. On a virtax without that page, the agent lets the source go after 15 seconds.

**If the agent ends**, virtax starts it again after a second, and the machine may have been held or copied meanwhile. So it writes down what it does before it does it, and goes on from there: a source is let go, and a copy that nobody repaired is stopped and refused. If it was away at the very moment of the snapshot, copies run for up to that second before they are stopped, and the report says that they may have used copied values. The kernel ends the agent last when memory runs out.

### What it uses of virtax

- **The guest service.** virtax puts the agent into every machine that asks for it, starts it again when it ends, and calls it at the three moments above.
- **The way in from the SDK.** `forkaudit report` and `check` call a method of the agent's own, `Report`, through `client.machine.service()`. The machine needs no open port and no network for it.
- **The page that virtax writes for the kernel**, with the generation id and the count of how often the machine went on. It is how the agent knows a source from a copy, and that the snapshot is over.

Two things would make such a service simpler, and safer. One is a hook after the capture: without it the agent watches that page to know when to let the source go. The other is an answer to `before-capture` that calls the snapshot off: now it is taken whatever a service says, so the agent has to refuse in each copy instead.

### What it finds, and what it writes

| Generator | How it is recognised | What the repair writes |
|---|---|---|
| OpenSSL 3.x, 4.0, 4.1, one for each thread and use | the shape of its struct, and pointers into OpenSSL's own code | 0 over the process id it remembers. OpenSSL takes that for a fork, and reseeds under its own locks |
| `Math.random` in V8, in Node and in Chromium: one for each context, and what seeds new contexts | the 64 numbers kept ready must follow from the state by xorshift128+. In Chromium, which has no names for anything, also where V8 keeps such a context, and that the first state follows from the seed | fresh state, and new numbers |
| Node's caches for `randomUUID` and `randomInt` | the variables of Node's crypto module, by name | "all used", so that Node fills them again. Where a thread may have the variable in hand, new bytes instead |
| The same in nanoid, uuid, uid, ws, undici and socket.io | the variables of the library, by name, also in a bundle | "all used" |
| BoringSSL, one for each thread, in Chromium and Bun 1.5.0 | the 60 words of its AES key must follow from the first 8, and two pointers into the program's own code | another number for the fork it remembers. BoringSSL takes that for a fork, and reseeds |
| Bun 1.5.0: the 2048 bytes it keeps ready for UUIDs and small requests | the count behind them says how many are given out: those must be zero, and the rest random | new bytes |
| Bun 1.5.0: WebKit's RC4 | 256 bytes that are all different, and how much it may still give | "may give nothing more", so that it takes new randomness |
| Python's `random` and each `Random()` | the type's name, and the shape of the state | a fresh Mersenne Twister |
| The Mersenne Twisters of C++, Ruby, PHP, numpy and GLib | [31 bits that must be right](#one-number-that-tells-on-the-rest), and a position or a pointer that fits | a fresh table, in which those bits are right too |
| Go's `math/rand`, one for each thread of Go's, and `rand.NewChaCha8` | the 256 bytes kept ready must follow from the seed and the count by Go's own form of ChaCha8 | a fresh seed, and new bytes made with it |
| What `Read` of Go's `math/rand` has left of a number | up to 7 bytes, beside the type and the address of what made them. The type must have code | nothing left, so that Go draws a new number |
| Go's `rand.NewSource` | two places in a table that are always 334 apart, and right behind them the 607 random numbers of it. All of it is one thing by what Go's runtime wrote down of its memory | a fresh table |
| numpy's `default_rng()` | the pointers to its state and to four functions of numpy's own, and a state that points to what is right behind it | a fresh state |
| Rust's `rand`, one for each thread, and `StdRng` and `ChaCha*Rng` | the 256 bytes kept ready must follow from the key and the count by ChaCha with 8, 12 or 20 rounds. One that made nothing yet: the shape of its struct, and a key that looks random | a fresh key, and new bytes made with it |
| Java's `SHA1PRNG` and `DRBG` | their classes, by the tables that Java's library has for debuggers | no state, or "reseed now", so that Java seeds it again itself. Where a thread is in the middle of it, fresh state instead |
| Java's `Random`, `SplittableRandom` and `ThreadLocalRandom`, so also `Math.random()` | their classes, by the same tables, and that something in the program still points to them, for Java leaves old ones behind | a fresh seed |
| PHP's `lcg_value()` and `uniqid("", true)` | PHP's own table of names says where its two numbers are, and both must be within their bounds | a fresh seed |
| Redis, Valkey, nginx, PostgreSQL's `random()` | the function that makes the values: its code says where its variables are | a fresh seed or key |
| MySQL's and MariaDB's `RAND()` | the struct with its constants | fresh state |
| SQLite's `randomblob()` and `random()` | its output must follow from its input by ChaCha20 | fresh state |
| The C library's `random()`, `rand()` and `lrand48()`, in glibc and musl | the struct with its pointers and constants, or in musl the variables that the functions' code refers to. One that was never seeded or used is left alone | a fresh table or seed |

The rule behind the middle column is that a repair writes into the memory of a running program, so a generator has to prove itself first.

### One number that tells on the rest

A Mersenne Twister is 624 numbers in a row (312 with 64 bits), and nothing in them says what they are. C++ keeps no name with them that could be looked for, and Ruby and PHP none that could be relied on. But the numbers are made anew in place, from the first to the last, and the last one is made from the first, which is new by then, and from itself as it was. Of what it was only the top bit went into it (the top 33 with 64 bits). So the other 31 bits can be worked out from the table alone, and have to be right. In random bytes they are so one time in two thousand million, and the position that is kept beside the table has to fit as well. Before the first number is drawn the table still follows from its seed, number by number, and that is checked instead.

### Keys that are being made

Fresh state is not enough for an RSA key that is half made. If the snapshot falls between its two primes, all copies have the first one in common and find a second one each. Then the greatest common divisor of two public keys is that prime, and both private keys are open to anyone who has the public ones. With an early version of the agent that only reseeded, this happened in 3 of 10 trials with Node 20 (the job `primes (without waiting)` of [this run](https://github.com/agadape/virtax-hackathon/actions/runs/51246100310)).

So the agent knows the nine functions in which OpenSSL makes keys and primes, and looks for them on the stack of every thread. It takes no snapshot in the middle of one. A key that takes longer than virtax waits for the hook, such as RSA with 16384 bits, means that the copies do not run.

### When it does not know

The agent looks at every file of code that the application has loaded. A copy is then in one of three states:

- `protected`: everything that was found was repaired.
- `partial`: there is something in it that takes randomness, and the agent does not know what it keeps. The copy runs, and the report names the file. With `strict` it does not run.
- `refused`: there is a generator for keys and tokens that the agent does not know, such as Deno, OpenSSL 1.1, a BoringSSL that the agent has not seen before, a version of Node or Bun it was never tried on, or a Java it cannot read; or a repair failed, or the agent was not there when the machine was copied. The application stays frozen in that copy. The source goes on.

**Do not take the snapshot while the program is still starting.** Copies made right after the machine began may be refused: the agent was not there yet, or Java had not set itself up. In [88 snapshots of four programs](https://github.com/agadape/virtax-hackathon/actions/runs/52090642799), 0 to 8 seconds after the start, Redis was refused only at 0 seconds, Tomcat up to 0.1 seconds, and Node and PostgreSQL never. The source goes on, and its next snapshot is looked at anew.

A copy that does not run says why where its owner looks first, in `vx machine logs`, with a line that begins with `forkaudit: this copy does not run`. `forkaudit report` tells more, and ends with 1. With `{"refused": "end"}` the agent ends the frozen program instead. Then virtax stops the machine, or with `--when-it-ends restart` starts the program afresh in it, where nothing is left of what was copied in memory.

## Use it in a cluster

`setup.sh` makes a new cluster of one, with the agent built from this repository. For a cluster that you have, add the published image to `cluster.toml`, and run `virtax-install up cluster.toml`:

```toml
[[cluster.guest_services]]
name = "forkaudit"
image = "ghcr.io/agadape/forkaudit:1.3.0"
command = ["/agent"]
hooks = ["before-capture", "after-start-from-point", "after-wake"]
```

Then ask for the service when you make a machine. Nothing else changes: take points and start copies as before.

```
BOOT=$(vx disk from-image docker.io/library/redis:8-alpine --name app-boot --json | jq -r .id)
vx disk wait "$BOOT"
M=$(vx machine create "$BOOT" --name app --service forkaudit --wait --json | jq -r .id)
```

The image is for x86-64, and nothing is in it but the agent. It was built from the tag [`v1.3.0`](https://github.com/agadape/virtax-hackathon/tree/v1.3.0) by [this run](https://github.com/agadape/virtax-hackathon/actions/runs/52752952111), and a number is never given twice. It was [added in this way](https://github.com/agadape/virtax-hackathon/actions/runs/52753336355) to a cluster that had none, and the whole proof ran with it there, and so did the cases with Java, .NET, Go, C++, Ruby, PHP, numpy and Bun.

**Do not use the older images.** 1.2.0 and all before it kill programs in .NET: those keep the code that they make in a file in memory, as long as all of the memory the machine has and nearly empty, and the agent read it from end to end, until no memory was left. I found that only when I tried [42 popular images](#what-the-agent-says-of-42-popular-images), after 1.2.0 was out. They also refuse the copies of a machine whose memory takes long to look through, about 10 seconds: the agent did not answer virtax meanwhile, and so was not told that it was in a copy. And 1.2.0 may break a program in Go that makes and drops many generators with `rand.NewSource`: it took one for a generator that was dropped already, and wrote over what Go had put in its place. A test program in Go 1.22 died of that in two of three runs of two minutes. It only warns of Java's `Random`. 1.1.0 may take a Java `SHA1PRNG` for idle that a thread is in, and the program then fails with a `NullPointerException`. That happened to the test program with Java 8 in 9 of 36 runs of two minutes. Since 1.1.1 all such runs went well. 1.1.1 does not repair the generators of Go, C++, Ruby, PHP and numpy, of which it warns, and refuses every Bun. 1.0.0 knows neither Rust's generators nor Java's.

To build it yourself instead, for a registry that your workers can reach:

```
docker run --rm -v "$PWD/agent:/src" -w /src -e CGO_ENABLED=0 golang:1.25 go build -trimpath -ldflags=-s -buildvcs=false -o agent .
docker build -t registry.example.com/forkaudit:1 agent
docker push registry.example.com/forkaudit:1
```

To make the machine from a program: this runs as `cli/example.js`, after `npm install` in `cli`:

```js
import { connect } from "virtax";
import { fork, report, start } from "./guard.js";

const client = await connect();
const source = await start(client, {
  name: "app",
  from: await client.image.oci("docker.io/library/redis:8-alpine"),
  services: [{ service: "forkaudit", config: {} }],
});
// Let the program become what you want copies of. Here that is once it answers.
const ask = async (machine, ...command) => Buffer.from((await client.machine.exec(machine, command)).output).toString().trim();
while ((await ask(source, "redis-cli", "ping")) !== "PONG") await new Promise((again) => setTimeout(again, 200));
const point = await client.machine.capture(source, {}, { wait: true });
const copy = await fork(client, point, { name: "copy" });
console.log((await report(client, copy)).state); // protected
for (const machine of [source, copy]) console.log(await ask(machine, "redis-cli", "ACL", "GENPASS")); // two passwords
process.exit();
```

From a shell, with the ids of the machines:

```
node cli/forkaudit.js check redis:8-alpine
node cli/forkaudit.js report "$M"
```

`check` ends with 0 only if every value was each copy's own, so it can stand in a pipeline.

The service takes three settings, as in `--config 'forkaudit={"strict":true}'`. `{"strict": true}` refuses where it would only warn. `{"refused": "end"}` is described above. `{"keep": ["python-random"]}` leaves a generator as it was copied, for simulations that must repeat; it exists only for those that make no secrets (`v8-math`, `python-random`, `mysql-rand`, `postgres-random`, `c-random`, `mersenne-twister`, `go-source`, `numpy-random`, `java-random`, `php-lcg`).

## How it was tested

All but the last line ran on GitHub's free runners, with virtax 0.1.25 on nested KVM, at commit `2c10c46`. The last ran on two machines of boxd, of 8 and 2 processors, with virtax 0.1.23, the image 1.1.0, and a small store of our own as the storage that virtax wants both to share.

| | What it does | Result |
|---|---|---|
| [`machines`](https://github.com/agadape/virtax-hackathon/actions/runs/52746341786) | 68 cases on real machines, each with a source and three copies: Node 20 to 26, Python 3.9 to 3.15 and numpy, Bun, Chromium, .NET, Go, C++, Ruby, PHP, Rust, Java 8 to 25, threads and child processes that come and go, five threads that do nothing but call `randomBytes`, PostgreSQL and MySQL while they write to the disk without a rest, 4 GiB of memory, a machine so slow that its copies must finish the search, RSA keys being made, and what must be refused | 68 of 68 as expected. In 60 cases with the agent none of 6,267,032 values was copied. In the three with Bun only `Math.random()` was, of which the agent warned. In two more it was told to leave the generators of Python and of Ruby as they were, and did. In the three cases without it 28,241 of 44,094 were |
| [`soak`](https://github.com/agadape/virtax-hackathon/actions/runs/52746341696) | holds, reads, repairs and lets go a running program in a container, thousands of times. Many of the programs never pause: they make values, keys or writes to the disk all the time. The program must not crash, its data must stay whole, and no value may come twice | 121 of 121 jobs, 184,737 rounds with 72 million values, no repair lost, no copy refused |
| [`broken.mjs`](test/broken.mjs), in the same run | takes 41 of the agent's precautions out, one at a time, and runs the tests that ought to notice | all 41 noticed. A test that passes without what it tests would prove nothing |
| [`check`](https://github.com/agadape/virtax-hackathon/actions/runs/52746341791), [`census`](https://github.com/agadape/virtax-hackathon/actions/runs/52746341622) | the two tables above | 25 of 25 jobs |
| [`survey`](https://github.com/agadape/virtax-hackathon/actions/runs/52746341748) | what the agent says of 42 popular images | all of them went on running, and no repair failed |
| [`prove`](https://github.com/agadape/virtax-hackathon/actions/runs/52746341690) | all of it from nothing, as above | proven, as in 21 of the 22 runs before it. In the other the agent already knew the Bun that the script had for one it must refuse. One of the 22 was [with 8 GB of the runner's memory taken away](https://github.com/agadape/virtax-hackathon/actions/runs/52336837278) |
| [`setup`](https://github.com/agadape/virtax-hackathon/actions/runs/52746341789) | `setup.sh` on computers that lack something: KVM, memory, disk, `sudo`, SSH, a new enough Node or kernel, an x86-64 processor, a free port | refused with the reason in all 11 cases, and it worked once the computer had it all |
| [`two-servers`](test/two-servers/result.txt) | copies on another server than the snapshot was taken on, for Redis, Node, Tomcat, PostgreSQL and MySQL. Then again after the source moved to the other server while it ran, and after it slept and woke on the first | no value copied with the agent, all copied that were expected to be without it |

One good run says little about what is rare, so the same things are done many times. That found most of what was wrong with the agent: a write into the memory of a thread that had just ended, a `Math.random` seed that one time in 32,768 was taken for something else, functions that make keys in Node 20, 22 and 24 which the agent did not see, the generator of Java's that was taken for idle while a thread was in it, a table of Go's that was taken to begin one number too early, and something in Bun that looked like its store of bytes. After each of the last two the program crashed. And two times in 1,888 the agent missed one of Ruby's tables and said nothing, most likely because Ruby was making it anew just then.

### What it costs

In the 64 of those cases that have the agent:

| | Median | Longest |
|---|---|---|
| to freeze the application | 3 ms | 2.9 s, for a MySQL that writes to its disk without a rest: a process that waits for the disk cannot be stopped before it has its answer. A PostgreSQL that does the same took 0.3 s, all others 10 ms at most |
| to look through its memory | 81 ms | 3.8 s, with 4 GiB in use. Soon after another snapshot 22 s, see below |
| in a copy, to wait for the kernel | 3 ms | 10 ms |
| in a copy, to repair | 38 ms | 339 ms |

After that the agent only looks once a second which files the application has loaded. Directus answered a login in 677 ms with the agent and in 672 ms without (medians of 1,916 logins after a snapshot, on [eight runners](https://github.com/agadape/virtax-hackathon/actions/runs/51604073937), on 24 December, with the agent as it was just before 1.0.0). The first logins in the source after a snapshot took 715 ms and 669 ms.

The real cost is in the source: a program stands still while its machine is captured. virtax alone does that too, the longer the more memory is in use. The agent adds the time to look through the memory, and a tenth of a second or so. This is what a Node program saw of it itself, in the median of [eight runners](https://github.com/agadape/virtax-hackathon/actions/runs/52120988986), whose processors differ, with virtax 0.1.23 (shortest and longest in brackets):

| Memory in use | virtax alone | with forkaudit |
|---|---|---|
| only Node's own | 0.10 s (0.06 to 0.11) | 0.19 s (0.14 to 0.25) |
| 1 GB more | 0.57 s (0.30 to 0.78) | 1.1 s (0.7 to 1.5) |
| 2 GB more | 1.0 s (0.5 to 1.4) | 2.0 s (1.4 to 2.7) |
| 4 GB more | 2.0 s (1.0 to 2.7) | 3.6 s (2.3 to 5.1) |

A second snapshot soon after the first can take much longer, for the memory is then slow to read: with 4.4 GB in use the agent looked through it in 11 to 19 seconds on [three runners](https://github.com/agadape/virtax-hackathon/actions/runs/52694395680), where the first time it took 1 to 4. virtax does not wait for that. It takes the snapshot, and the source and each copy finish the search by themselves before the program goes on.

So the source stands still for nearly twice as long. It could be spared that if each copy looked through its memory itself. I built that and [measured it](https://github.com/agadape/virtax-hackathon/actions/runs/52119976855): with 4 GB the source then stood still for no longer than with virtax alone, but a copy needed 14 to 18 seconds before it ran, for it has to fetch all of its memory first, and not half a second as now. Copies are what a snapshot is for, so the agent looks in the source.

## What it does not do

- **It cannot take back secrets from before the snapshot.** A session key or a TLS key that was in memory is in every copy. Take the snapshot before such things are made, or change them afterwards.
- **In Java it knows only the generators of Java's own library.** A `SecureRandom` from another one, such as Bouncy Castle, is only warned of. A `SHA1PRNG` or `Random` that a program seeded itself, to get the same numbers again, gets fresh state too, unless [`keep`](#use-it-in-a-cluster) says `java-random`. A copy does not run if its Java uses ZGC or Shenandoah, has its addresses or headers in another form than usual (which is so with a heap of 32 GB or more), or is OpenJ9.
- **It does not repair every generator of every language.** Which, and why, is [below](#what-it-leaves-and-why).
- **It cannot see a generator that a program wrote for itself**, seeded with the time, for instance. It looks like any other arithmetic. The agent warns of code that asks the kernel for random bytes by a name it can read, or that has the numbers of a Mersenne Twister in it.
- **Some of that it does not see either, and then says nothing.** I tried three such programs. One makes its tokens from the 16 random bytes that the kernel gives every program at its start (`AT_RANDOM`). One is linked dynamically, and asks the kernel with a system call of its own instead of the C library's function. The third is a shell script with Bash's `$RANDOM`. Copies of each had the same values, and the agent was silent. `forkaudit check` compares what copies really give, so it does not depend on what the agent knows: [it marked the first](https://github.com/agadape/virtax-hackathon/actions/runs/52331936600) and [the third](https://github.com/agadape/virtax-hackathon/actions/runs/52332037812) as copied, and ended with 1. Run it on your own program before you rely on `protected`.
- **An OpenSSL that does not name its functions**, as in Python's `cryptography` package: the agent waits as long as it can for a moment when no thread is in it. If there is none, it only warns, for it cannot tell a key from other work.
- **It cannot tell when Bun makes a key.** Bun does not name its functions, so the agent waits for a moment when no thread of it computes. A Bun that never rests is refused.
- **It was only run on x86-64.** The code has the numbers for arm64, but was never tried there. Finding the state of Redis, nginx, PostgreSQL and musl reads x86-64 instructions, and only on x86-64 does the agent see that the snapshot is taken.
- **It leaves the kernel's `boot_id` as it is**, which is the same in every copy.
- **It depends on how programs lay out their memory.** That is why it has a list of the versions it knows, and refuses a newer Node or Bun until someone has tried it. Of Bun it knows only 1.5.0.

### What it leaves, and why

A repair writes into a running program, so a generator has to prove itself first: there must be more in memory than its state, and that has to follow from the state. Where nothing does, a repair would be a guess, and a wrong guess breaks the program. The agent says so instead.

| | Why not | So the agent |
|---|---|---|
| Rust: `SmallRng` | 32 bytes of state and nothing else. Any 32 random bytes in memory look the same, a key of the program's for instance | warns |
| Rust: `fastrand` | 8 bytes, for each thread | warns |
| Go: `rand.NewPCG` | 16 bytes of state and nothing else | warns |
| Go: `math/rand` before Go 1.22 | another generator, with a lock. Those versions get no more fixes from Go | warns |
| Python: numpy's `Philox` and `SFC64` | a program has them only if it asks for them by name. They could be found as `default_rng()` is, but I did not build it | warns, if there is one |
| ClickHouse: its own generator, with which it also tags its answers over HTTP | another PCG, 16 bytes and nothing else | warns of ClickHouse, but does not name this one |
| .NET: `Random` | 32 bytes of state in an object that .NET moves about. Only .NET's own tables say which object that is, and I did not work those out, as I did for Java | warns |
| Java: a `Random` whose number is so small that it could be a count or a time, if something else leads to that number too | Java keeps counts in the same kind of object, and a count must not be written over. Then nothing tells the two apart. None of the 42 `Random`s in six well-known programs [had that](https://github.com/agadape/virtax-hackathon/actions/runs/52745517119), even with every number taken for small, as after three days without a restart. My test program provokes it | warns |
| Erlang: `rand` | the state is a value like any other, and is copied at each use | warns |
| C++ compiled with Clang's own library | it makes its numbers one at a time, so there is never a table that is made as a whole | warns, if the program has the numbers of a Mersenne Twister in it |
| C++: a Mersenne Twister that was seeded with a `std::seed_seq` and has given no number yet | its table does not follow from one seed | says nothing. Once it gave a number it is found |
| Bun: `Math.random` | 16 bytes of state, and beside them only the seed it began with, which nothing follows from any more once it gave many numbers | warns |
| Bun before 1.5.0 | what it gave out of its store stayed there, so nothing in memory proves which bytes are the store | refuses |
| Deno, MongoDB, OpenSSL 1.1 | generators for keys, each with a layout of its own that I did not work out | refuses |

A few bytes can be left in a generator that is repaired: `Read` of Go's `ChaCha8` keeps up to 7 that it has not given out yet, and the agent does not warn of them.

## What is new

The problem is known. Linux reseeds itself in a copied machine, [Brooker and others](https://arxiv.org/abs/2102.12892) described in 2021 why that does not reach the programs, and there are open proposals and reports at [OpenSSL](https://github.com/openssl/openssl/pull/33286), [Node](https://github.com/nodejs/node/issues/66880) and [Bun](https://github.com/oven-sh/bun/issues/47213). Those have each program or library learn that it was copied.

Other entries of this hackathon met it as well, and two of them set out to solve it:

- [Twin Check](https://github.com/Gokuljawahar/twin-check) knows no generator at all. It changes pieces of a program's memory in dozens of throwaway copies until the values change, and so finds the state by experiment. That can work for a program that nobody has described, where this agent would only warn. It takes about half a minute, needs a command that gives a value, and is meant as a demonstration. forkaudit knows its generators beforehand, and repairs every copy before the program runs in it. It repaired C++'s and Ruby's generators before this did, and that is why they are repaired here now, and Go's and PHP's with them.
- [Selfsame](https://github.com/Paulos-ui/selfsame) finds what a copy repeats, by asking whatever answers at the ports of a machine, and starts or loads the program anew in the copy, which can be held until that is done. That works for anything that can be started again, at the price of what it had in memory, which the agent keeps.
- [Ferry](https://github.com/iftikar0016/ferry), which carries running machines elsewhere, writes that the shop in its demo, a Node program that picks its customers at random, had the same ones in two visits: all 566 orders that were compared.
- [vxpg](https://github.com/gifarz/vxpg), which makes branches of PostgreSQL 17, gives `random()` a new seed in each, with an extension that it loads into PostgreSQL.

What I did not find anywhere is a tool that repairs programs as they are, in every copy and before they run there, without losing what they have in memory, or a list of which well-known programs are affected. This is both, together with a check that anyone can run on a program of their own.

Everything here was written during the hackathon, from 22 December 2026 on. The agent uses only Go's standard library, and the host tool only virtax's SDK.

On the way I found a bug in virtax, that two disks made at the same time can leave an image unusable, and reported it with a script that shows it: [boxd-sh/virtax#1944](https://github.com/boxd-sh/virtax/issues/1944). It was fixed the same day in [#1947](https://github.com/boxd-sh/virtax/pull/1947), which came with virtax 0.1.20. On 0.1.21 the same script went through on [ten clusters of ten](https://github.com/agadape/virtax-hackathon/actions/runs/51805402902), where before it failed on nine.

## What is where

- `agent/`: the guest service. `guard.go` has the hooks and the states, `comeback.go` what virtax tells and what outlives the agent, `generators.go`, `v8.go`, `pools.go`, `programs.go`, `clib.go`, `rust.go`, `java.go`, `javaplay.go`, `golang.go`, `gospans.go`, `twister.go`, `numpy.go`, `boring.go`, `bun.go` and `chromium.go` what it finds, `threads.go` and `registers.go` where threads stand and what they have in hand, `system.go` what it knows of files.
- `cli/`: the host tool. `check.js` is the comparison, `popular.js` how to ask each of the 21 programs, `ports.js` how to ask any other server.
- `test/` and `.github/workflows/`: the tests above, and `pause`, which measures how long the source stands still.
- `evidence/`: what the copies answered in the runs above, and `verify.mjs`, which counts it again.
- `docs/`: [the site](https://forkaudit.vercel.app/), [the page where you ask two copies](https://forkaudit.vercel.app/ask.html), and `record.js`, which recorded their answers.
- `setup.sh`, `prove.sh`: a cluster from nothing, and the proof.

The license is [MIT](LICENSE).
