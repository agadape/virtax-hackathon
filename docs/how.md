# How forkaudit works

[Back to the README](../README.md)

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

## What it uses of virtax

- **The guest service.** virtax puts the agent into every machine that asks for it, starts it again when it ends, and calls it at the three moments above.
- **The way in from the SDK.** `forkaudit report` and `check` call a method of the agent's own, `Report`, through `client.machine.service()`. The machine needs no open port and no network for it.
- **The page that virtax writes for the kernel**, with the generation id and the count of how often the machine went on. It is how the agent knows a source from a copy, and that the snapshot is over.

Two things would make such a service simpler, and safer. One is a hook after the capture: without it the agent watches that page to know when to let the source go. The other is an answer to `before-capture` that calls the snapshot off: now it is taken whatever a service says, so the agent has to refuse in each copy instead.

## What it finds, and what it writes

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

## One number that tells on the rest

A Mersenne Twister is 624 numbers in a row (312 with 64 bits), and nothing in them says what they are. C++ keeps no name with them that could be looked for, and Ruby and PHP none that could be relied on. But the numbers are made anew in place, from the first to the last, and the last one is made from the first, which is new by then, and from itself as it was. Of what it was only the top bit went into it (the top 33 with 64 bits). So the other 31 bits can be worked out from the table alone, and have to be right. In random bytes they are so one time in two thousand million, and the position that is kept beside the table has to fit as well. Before the first number is drawn the table still follows from its seed, number by number, and that is checked instead.

## Keys that are being made

Fresh state is not enough for an RSA key that is half made. If the snapshot falls between its two primes, all copies have the first one in common and find a second one each. Then the greatest common divisor of two public keys is that prime, and both private keys are open to anyone who has the public ones. With an early version of the agent that only reseeded, this happened in 3 of 10 trials with Node 20 (the job `primes (without waiting)` of [this run](https://github.com/agadape/virtax-hackathon/actions/runs/51246100310)).

So the agent knows the nine functions in which OpenSSL makes keys and primes, and looks for them on the stack of every thread. It takes no snapshot in the middle of one. A key that takes longer than virtax waits for the hook, such as RSA with 16384 bits, means that the copies do not run.

## When it does not know

The agent looks at every file of code that the application has loaded. A copy is then in one of three states:

- `protected`: everything that was found was repaired.
- `partial`: there is something in it that takes randomness, and the agent does not know what it keeps. The copy runs, and the report names the file. With `strict` it does not run.
- `refused`: there is a generator for keys and tokens that the agent does not know, such as Deno, OpenSSL 1.1, a BoringSSL that the agent has not seen before, a version of Node or Bun it was never tried on, or a Java it cannot read; or a repair failed, or the agent was not there when the machine was copied. The application stays frozen in that copy. The source goes on.

**Do not take the snapshot while the program is still starting.** Copies made right after the machine began may be refused: the agent was not there yet, or Java had not set itself up. In [88 snapshots of four programs](https://github.com/agadape/virtax-hackathon/actions/runs/52090642799), 0 to 8 seconds after the start, Redis was refused only at 0 seconds, Tomcat up to 0.1 seconds, and Node and PostgreSQL never. The source goes on, and its next snapshot is looked at anew.

A copy that does not run says why where its owner looks first, in `vx machine logs`, with a line that begins with `forkaudit: this copy does not run`. `forkaudit report` tells more, and ends with 1. With `{"refused": "end"}` the agent ends the frozen program instead. Then virtax stops the machine, or with `--when-it-ends restart` starts the program afresh in it, where nothing is left of what was copied in memory.

## A machine-id and SSH host keys of its own

This is done only with `{"identity": true}`, in a copy, after the generators are repaired and before the application goes on. Without it the report has a note that says what of this the copy shares with its source.

1. **machine-id.** `/etc/machine-id` and D-Bus's own file get a new one, if there was one. Where both had the same, they have the same again.
2. **SSH host keys.** The agent takes the keys in `/etc/ssh`, and those that the server's settings and arguments name, also in files that those include. If it cannot see all of that, or if a certificate names a key, the copy does not run. In the place of each it writes another of the same kind and strength, in OpenSSH's own form, with the same owner, rights and comment.
3. **The server.** It has its keys in memory as well, so new files alone would change nothing. The agent leaves it the signal with which one tells it to read its settings again. It gets that when it is let go, before it waits for another connection. A server that was still starting does not wait for that signal yet and would end by it, so then the copy does not run either.

The agent follows links by itself, as the program would see them: a link of the program's to `/keys` must not lead to the agent's own files.
