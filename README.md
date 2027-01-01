# forkaudit

virtax can copy a running machine in a fraction of a second. Every copy gets the same memory, and with it the same state of each random number generator in it. So copies go on to make the same "random" values: passwords, login tokens, keys. Going back to an earlier point is a copy too: the machine then gives out once more the tokens that it has given to others since.

forkaudit is a guest service for virtax that repairs this in programs as they are, without a change to them. It holds the application still while virtax takes the snapshot, finds the generators in its memory, and gives every copy fresh state before anything of the application runs there. Where it sees something that it cannot repair, it says so, or does not let the copy run. [What it does not see](docs/limits.md) `forkaudit check` finds, by comparing what copies give.

This is one Redis copied into two, one for Alice and one for Bob. Each copy then makes a password of its own with `ACL GENPASS`:

![With virtax alone both copies make the same new password, and Alice reads Bob's data with hers. With forkaudit each copy makes its own, and Bob's Redis refuses Alice.](docs/redis.svg)

That is part of [a run on GitHub](https://github.com/agadape/virtax-hackathon/actions/runs/52118814124), at the speed it had. [Ask two copies yourself](https://forkaudit.vercel.app/ask.html), of Redis, Directus or Tomcat: the page has the answers that real ones gave.

| | virtax alone | with forkaudit |
|---|---|---|
| 21 well-known programs, as they are published | in 15 of them copies gave the same new password, token or id | in none. MongoDB's do not run, or start anew |
| new values from copies in 66 cases on real machines | | 6,403,382, none of them copied |

[The raw answers](evidence/) are here, and `node evidence/verify.mjs` counts them again without the checker.

This is not a bug in virtax. It tells the kernel of each copy that it was copied, and the kernel then takes fresh randomness. But many programs ask the kernel once and go on from memory of their own, and nothing tells them. [virtax's guide](https://docs.virtax.dev/build/fork#watch-out-for) now warns of it, and advises to read from the kernel or to start the program again. forkaudit is for the programs where you can do neither.

Outside of virtax the gap is open as well. [Agent Substrate](https://github.com/agent-substrate/substrate/pull/1524), which runs agents in small machines, now reseeds the kernel of a restored one, and leaves what programs hold to the programs. [PandaStack](https://www.pandastack.ai/blog/snapshot-clone-randomness-problem-explained/), which copies machines too, describes the same and leaves it to whoever writes the application.

## Where to look first

| If you have | |
|---|---|
| a minute | the picture above, [the page where you ask two copies](https://forkaudit.vercel.app/ask.html), and [the one where a story is copied into eight](https://forkaudit.vercel.app/fates.html) |
| five | [eight tries from one point](#eight-tries-from-one-point), [how it works](#how-it-works), and [what it does not do](#what-it-does-not-do) |
| ten, most of them waiting | [the whole proof on a runner of GitHub's](#prove-it), without a server, or with a program of your own |
| longer | [`guard.go`](agent/guard.go), then [`generators.go`](agent/generators.go) and [`threads.go`](agent/threads.go), and [how it was tested](docs/tests.md) |

## Eight tries from one point

It is not only about secrets. One copies a running program to try more than one thing from where it is: an agent, a search, a simulation. If the copies draw the same numbers, they all try the same thing.

A language model writes a story, and in the middle of a sentence its machine is copied into eight ([see it](https://forkaudit.vercel.app/fates.html), [this run](https://github.com/agadape/virtax-hackathon/actions/runs/52760517696)):

> **virtax alone.** Tom's day began early, just before sunrise, when he would climb into the tower to start his
>
> 1 to 8: *day's chores. As the sun rose higher in the sky, Tom's eyes would adjust to the brightness ...*

> **With forkaudit.** One day, a storm rolled in, and the
>
> 1: *keeper felt the pressure of the waves bear down on her. She was trapped ...*<br>
> 2: *keeper felt a presence standing beside her. It was a soft whisper in her ear ...*<br>
> 3: *keeper's lifeguard had gone missing. A small boat had drifted away ...*<br>
> 4: *keeper's thoughts turned to the mysterious door she'd spotted earlier in the evening ...*<br>
> 5 to 8: [four more](evidence/eight.jsonl)

It is the same with a search for a short way through 120 towns. With virtax alone eight copies found one way, eight times. With forkaudit they found eight. In the mean of six rounds the best of the eight was 8.68 long, and the one 8.77, though in two of the six the one was shorter, by luck. The model runs in llama.cpp as it is published, the search is 23 lines of Python, and neither knows of forkaudit. Do it yourself: [`eight.js`](cli/demo/eight.js), or the workflow `eight` in a fork of this repository.

Where copies are to repeat what the source does, [`keep`](#use-it-in-a-cluster) leaves a generator as it is.

## What copies have in common

| | virtax alone | with forkaudit |
|---|---|---|
| Redis, Valkey, PostgreSQL, MySQL, MariaDB, Tomcat, nginx, Uptime Kuma | **copied** | its own |
| Directus, Etherpad, Node-RED, SurrealDB, Vector, RabbitMQ | **copied** | its own. Something else in them the agent does not know, and it says what |
| MongoDB | **copied** | does not run, or [starts anew](#when-it-cannot-repair) |
| Jupyter, Caddy, HAProxy, Gitea, Grafana, phpMyAdmin | its own | its own |
| Node, Python, Go, C, C++, Ruby, PHP, Rust, Java, .NET, Bun, Chromium | **copied** | its own, with [a few exceptions](docs/limits.md#what-it-leaves-and-why) that the agent warns of |

[What was asked of each, and what the agent says of 42 more images](docs/programs.md).

## Prove it

**On GitHub, without a server.** Fork this repository, open Actions and allow workflows there, choose `prove` and press "Run workflow". It turns a fresh runner into a virtax cluster of one, does what the picture above shows, and then compares what copies of five programs give, with virtax alone and with forkaudit. It took 5 to 13 minutes each time, and ends with `PROVEN` or with what was not. [This is what it looks like](https://github.com/agadape/virtax-hackathon/actions/runs/52864991684).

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

## How it works

The agent is one static Go program with no dependencies. virtax runs it beside the application as a guest service, and calls it at three moments.

1. **Before the snapshot** it freezes the application, reads its memory and finds the generators. Each has to prove itself by facts that hold only for it: numbers that follow from the state, pointers into the library's own code. If a thread is using one, or is making a key, the agent lets the application go on for half a millisecond and tries again.
2. **In each copy**, where the application wakes up frozen, it waits until the kernel has reseeded, gives every generator fresh state, and only then lets the application go on.
3. **In the source** it lets the application go on as soon as the snapshot is taken. It sees that in the page that virtax writes for the kernel.

It needs no change to the program, no debug symbols and no restart: what the program has in memory stays, and so do its connections.

[All of it](docs/how.md): every kind of generator and what proves it, the 31 bits that give a Mersenne Twister away, and why a snapshot in the middle of an RSA key opens both copies' keys.

### When it cannot repair

A copy is `protected` if everything that was found was repaired, `partial` if there is something that the agent does not know, which it names, and `refused` if that makes keys or tokens. A refused copy does not run, and says why in `vx machine logs`.

If a program may lose what it has in memory, it need not come to that. With this it is started anew in each copy whenever the agent finds something that it cannot repair, and has there what is on its disk:

```
vx machine create "$BOOT" --service forkaudit --when-it-ends restart \
  --config 'forkaudit={"strict":true,"refused":"end"}'
```

So copies of Deno, MongoDB and .NET's `Random` have [nothing in common either](https://github.com/agadape/virtax-hackathon/actions/runs/52864991368). `forkaudit check --restart` compares them in this way.

### A machine-id and SSH host keys of its own

Random state is not all that tells one machine from another. A copy also has the `/etc/machine-id` of its source, and the same SSH host keys: whoever holds one copy can pass for all others. With `{"identity": true}` each copy gets its own before anything of the application runs there. The keys have the kind, strength, owner and rights of the old ones. OpenSSH's server reads them again before it takes another connection, and sessions that are open stay open. This took 0.1 to 0.8 s in [the test](https://github.com/agadape/virtax-hackathon/actions/runs/52864992625).

It is off unless you ask, for whoever goes back to an earlier point may want the machine to be known by the same key as before. A key with a certificate, and one that is encrypted, the agent cannot replace. Then the copy does not run.

Use it from 1.4.1 on: 1.4.0 [kept the old keys of some servers](docs/limits.md#the-older-images).

## Use it in a cluster

`setup.sh` makes a new cluster of one, with the agent built from this repository. For a cluster that you have, add the published image to `cluster.toml`, and run `virtax-install up cluster.toml`:

```toml
[[cluster.guest_services]]
name = "forkaudit"
image = "ghcr.io/agadape/forkaudit:1.4.1"
command = ["/agent"]
hooks = ["before-capture", "after-start-from-point", "after-wake"]
```

Then ask for the service when you make a machine. Nothing else changes: take points and start copies as before.

```
BOOT=$(vx disk from-image docker.io/library/redis:8-alpine --name app-boot --json | jq -r .id)
vx disk wait "$BOOT"
M=$(vx machine create "$BOOT" --name app --service forkaudit --wait --json | jq -r .id)
```

The image is for x86-64, and nothing is in it but the agent. It was built from the tag [`v1.4.1`](https://github.com/agadape/virtax-hackathon/tree/v1.4.1) by [this run](https://github.com/agadape/virtax-hackathon/actions/runs/52875870236), and a number is never given twice. It was [added in this way](https://github.com/agadape/virtax-hackathon/actions/runs/52876491178) to a cluster that had none, and the whole proof ran with it there, and so did the cases with Java, .NET, Go, C++, Ruby, PHP, numpy, Bun, Deno and SSH.

**Do not use 1.2.0 or older.** They kill programs in .NET, and may break some in Go. All before 1.4.1 can miss a busy `SHA1PRNG` of Java's: [what was wrong](docs/limits.md#the-older-images).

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

The service takes four settings, as in `--config 'forkaudit={"strict":true}'`. `{"strict": true}` refuses where it would only warn. `{"refused": "end"}` ends a program that must not run instead of leaving it frozen, and `{"identity": true}` gives each copy [an identity of its own](#a-machine-id-and-ssh-host-keys-of-its-own). `{"keep": ["python-random"]}` leaves a generator as it was copied, for simulations that must repeat; it exists only for those that make no secrets (`v8-math`, `python-random`, `mysql-rand`, `postgres-random`, `c-random`, `mersenne-twister`, `go-source`, `numpy-random`, `java-random`, `php-lcg`).

## How it was tested

On real machines of virtax 0.1.25, on GitHub's free runners. On 1 January the same agent passed again on virtax 0.1.29: [all 76 cases](https://github.com/agadape/virtax-hackathon/actions/runs/53072750427), and [the proof](https://github.com/agadape/virtax-hackathon/actions/runs/53072747212). [Each run, and what the agent costs](docs/tests.md).

| | |
|---|---|
| [`machines`](https://github.com/agadape/virtax-hackathon/actions/runs/52864992625) | 76 cases on real machines, each with a source and three copies. All 76 went as expected, and the agent named every value that was copied, or had been told to leave it |
| [`soak`](https://github.com/agadape/virtax-hackathon/actions/runs/52872354702) | running programs held, repaired and let go 187,920 times, while they made 108 million values. None crashed, no value came twice |
| [`clones`](https://github.com/agadape/virtax-hackathon/actions/runs/53074702111) | whole machines: 1,211,597 copies of Redis, nginx, Tomcat, Node and Python, each asked as soon as it ran. All gave values of their own: of 314 million, none came twice. In each the program was the one that had been copied, with what it had in memory |
| [`broken.mjs`](test/broken.mjs) | takes 55 of the agent's precautions out, one at a time. The tests noticed each |
| [`check`](https://github.com/agadape/virtax-hackathon/actions/runs/52864991368), [`census`](https://github.com/agadape/virtax-hackathon/actions/runs/52864992572) | what copies have in common, as above, and in 40 checks of plain runtimes, libraries and other servers |
| [`two-servers`](test/two-servers/result.txt) | copies on another server than the snapshot, on two machines of boxd |

A program stands still while its machine is captured, with virtax alone too. With the agent that takes nearly twice as long: 0.19 s instead of 0.10 s for a small Node program, 2.0 s instead of 1.0 s with 2 GB in use. In a copy the repair takes 0.04 s.

## What it does not do

- **It cannot take back secrets from before the snapshot.** A session key or a TLS key that was in memory is in every copy. Take the snapshot before such things are made, or change them afterwards.
- **It cannot see a generator that a program wrote for itself**, and some of that it does not even warn of: I tried three such programs, and it was silent. `forkaudit check` compares what copies really give, and found two of them. Run it on your own program before you rely on `protected`.
- **It knows a list of versions**, for it depends on how programs lay out their memory. It refuses a newer Node or Bun until someone has tried it.
- **It was only run on x86-64.**
- **It leaves the kernel's `boot_id` as it is**, which is the same in every copy.

[All limits, and why it leaves some generators alone](docs/limits.md).

## What is new

The problem is known. Linux reseeds itself in a copied machine, [Brooker and others](https://arxiv.org/abs/2102.12892) described in 2021 why that does not reach the programs, and there are open proposals and reports at [OpenSSL](https://github.com/openssl/openssl/pull/33286), [Node](https://github.com/nodejs/node/issues/66880) and [Bun](https://github.com/oven-sh/bun/issues/47213). Those have each program or library learn that it was copied.

Other entries of this hackathon met it as well, and some set out to solve it or a part of it:

- [Twin Check](https://github.com/Gokuljawahar/twin-check) knows no generator at all. It changes pieces of a program's memory in dozens of throwaway copies until the values change, and so finds the state by experiment. That can work for a program that nobody has described, where this agent would only warn. It takes about half a minute, needs a command that gives a value, and is meant as a demonstration. forkaudit knows its generators beforehand, and repairs every copy before the program runs in it. It repaired C++'s and Ruby's generators before this did, and that is why they are repaired here now, and Go's and PHP's with them.
- [Selfsame](https://github.com/Paulos-ui/selfsame) finds what a copy repeats, by asking whatever answers at the ports of a machine, and starts or loads the program anew in the copy, which can be held until that is done. That works for anything that can be started again, at the price of what it had in memory, which the agent keeps.
- [Ferry](https://github.com/iftikar0016/ferry), which carries running machines elsewhere, writes that the shop in its demo, a Node program that picks its customers at random, had the same ones in two visits: all 566 orders that were compared.
- [vxpg](https://github.com/gifarz/vxpg), which makes branches of PostgreSQL 17, gives `random()` a new seed in each, with an extension that it loads into PostgreSQL.
- [vxmeta](https://github.com/Pradumnasaraf/vxmeta) gives a copy of a cloud machine its own machine-id, SSH host keys and host name, a second or more after it wakes up, and reseeds its kernel. It is made for machines set up by cloud-init, and leaves the programs' own generators.
- [brink](https://github.com/ericxu1070/brink) searches for rare failures by copying a program just before them, so its copies need luck of their own. It has the program take a new seed when it gets a signal.

What I did not find anywhere is a tool that repairs programs as they are, in every copy and before they run there, without losing what they have in memory. This is one, together with a check that anyone can run on a program of their own.

Everything here was written during the hackathon, from 22 December 2026 on. The agent uses only Go's standard library, and the host tool only virtax's SDK.

On the way I found a bug in virtax, that two disks made at the same time can leave an image unusable, and reported it with a script that shows it: [boxd-sh/virtax#1944](https://github.com/boxd-sh/virtax/issues/1944). It was fixed the same day in [#1947](https://github.com/boxd-sh/virtax/pull/1947), which came with virtax 0.1.20. On 0.1.21 the same script went through on [ten clusters of ten](https://github.com/agadape/virtax-hackathon/actions/runs/51805402902), where before it failed on nine.

## What is where

- `agent/`: the guest service. `guard.go` has the hooks and the states, `comeback.go` what virtax tells and what outlives the agent, `generators.go`, `v8.go`, `pools.go`, `programs.go`, `clib.go`, `rust.go`, `java.go`, `javaplay.go`, `golang.go`, `gospans.go`, `twister.go`, `numpy.go`, `boring.go`, `bun.go` and `chromium.go` what it finds, `identity.go` the machine-id and SSH host keys, `threads.go` and `registers.go` where threads stand and what they have in hand, `system.go` what it knows of files.
- `cli/`: the host tool, and `demo/` with what is shown above. `check.js` is the comparison, `popular.js` how to ask each of the 21 programs, `ports.js` how to ask any other server.
- `test/` and `.github/workflows/`: the tests above, and `pause`, which measures how long the source stands still.
- `evidence/`: what the copies answered in the runs above, and `verify.mjs`, which counts it again.
- `docs/`: the long versions of this page ([how](docs/how.md), [programs](docs/programs.md), [tests](docs/tests.md), [limits](docs/limits.md)), [the site](https://forkaudit.vercel.app/), [the page where you ask two copies](https://forkaudit.vercel.app/ask.html), [the one with eight stories](https://forkaudit.vercel.app/fates.html), and `record.js`, which recorded their answers.
- `setup.sh`, `prove.sh`: a cluster from nothing, and the proof.

The license is [MIT](LICENSE).
