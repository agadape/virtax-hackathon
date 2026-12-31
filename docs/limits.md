# What forkaudit does not do, and why

[Back to the README](../README.md)

## What it does not do

- **It cannot take back secrets from before the snapshot.** A session key or a TLS key that was in memory is in every copy. Take the snapshot before such things are made, or change them afterwards.
- **In Java it knows only the generators of Java's own library.** A `SecureRandom` from another one, such as Bouncy Castle, is only warned of. A `SHA1PRNG` or `Random` that a program seeded itself, to get the same numbers again, gets fresh state too, unless [`keep`](../README.md#use-it-in-a-cluster) says `java-random`. A copy does not run if its Java uses ZGC or Shenandoah, has its addresses or headers in another form than usual (which is so with a heap of 32 GB or more), or is OpenJ9.
- **It does not repair every generator of every language.** Which, and why, is [below](#what-it-leaves-and-why).
- **It cannot see a generator that a program wrote for itself**, seeded with the time, for instance. It looks like any other arithmetic. The agent warns of code that asks the kernel for random bytes by a name it can read, or that has the numbers of a Mersenne Twister in it.
- **Some of that it does not see either, and then says nothing.** I tried three such programs. One makes its tokens from the 16 random bytes that the kernel gives every program at its start (`AT_RANDOM`). One is linked dynamically, and asks the kernel with a system call of its own instead of the C library's function. The third is a shell script with Bash's `$RANDOM`. Copies of each had the same values, and the agent was silent. `forkaudit check` compares what copies really give, so it does not depend on what the agent knows: [it marked the first](https://github.com/agadape/virtax-hackathon/actions/runs/52331936600) and [the third](https://github.com/agadape/virtax-hackathon/actions/runs/52332037812) as copied, and ended with 1. Run it on your own program before you rely on `protected`.
- **An OpenSSL that does not name its functions**, as in Python's `cryptography` package: the agent waits as long as it can for a moment when no thread is in it. If there is none, it only warns, for it cannot tell a key from other work.
- **It cannot tell when Bun makes a key.** Bun does not name its functions, so the agent waits for a moment when no thread of it computes. A Bun that never rests is refused, and on a slow computer also one that hardly rests.
- **It was only run on x86-64.** The code has the numbers for arm64, but was never tried there. Finding the state of Redis, nginx, PostgreSQL and musl reads x86-64 instructions, and only on x86-64 does the agent see that the snapshot is taken.
- **It leaves the kernel's `boot_id` as it is**, which is the same in every copy.
- **Of an identity it renews the machine-id and OpenSSH's host keys**, and only if asked. Another SSH server, such as Dropbear or the one in Gitea, keeps its keys. So does a program that read the machine-id before the snapshot. A login that was already begun at the snapshot goes on with the old keys. A server that was started with next to no environment has no room to tell with what it was started: such a copy does not run.
- **It depends on how programs lay out their memory.** That is why it has a list of the versions it knows, and refuses a newer Node or Bun until someone has tried it. Of Bun it knows only 1.5.0.

## What it leaves, and why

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

## The older images

**Do not use `identity` with 1.4.0.** An SSH server that was started as `sshd -Def /config`, with `-o "HostKey /key"` or under Alpine's name `sshd.pam` kept the keys of its source, and the agent did not say so. One that was still starting at the snapshot ended in the copy. I found that a day later by going through the code once more, and 1.4.1 has it right, [tested with servers as they are](../agent/identity_test.go).

**1.4.0 and all before it can miss a `SHA1PRNG` of Java's** that was giving out more bytes than it had ready at the moment of the snapshot. Java counts what it gives out past 20 then, and the agent took that for something else. All copies went on with the same numbers, and the agent said `protected`. I found it when one of 76 cases on real machines failed that had always passed before. My endurance test had not seen it, because it only looked at the generators that were found. Now it [asks for 100 bytes at a time and proves that the busiest one is among them](../agent/java_test.go). 1.4.1 has it right.

**Do not use the images before 1.3.0.** 1.2.0 and all before it kill programs in .NET: those keep the code that they make in a file in memory, as long as all of the memory the machine has and nearly empty, and the agent read it from end to end, until no memory was left. I found that only when I tried [42 popular images](programs.md#what-the-agent-says-of-42-popular-images), after 1.2.0 was out. They also refuse the copies of a machine whose memory takes long to look through, about 10 seconds: the agent did not answer virtax meanwhile, and so was not told that it was in a copy. And 1.2.0 may break a program in Go that makes and drops many generators with `rand.NewSource`: it took one for a generator that was dropped already, and wrote over what Go had put in its place. A test program in Go 1.22 died of that in two of three runs of two minutes. It only warns of Java's `Random`. 1.1.0 may take a Java `SHA1PRNG` for idle that a thread is in, and the program then fails with a `NullPointerException`. That happened to the test program with Java 8 in 9 of 36 runs of two minutes. Since 1.1.1 all such runs went well. 1.1.1 does not repair the generators of Go, C++, Ruby, PHP and numpy, of which it warns, and refuses every Bun. 1.0.0 knows neither Rust's generators nor Java's.
