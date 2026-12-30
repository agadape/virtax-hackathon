# How forkaudit was tested, and what it costs

[Back to the README](../README.md)

## How it was tested

All but the last line ran on GitHub's free runners, with virtax 0.1.25 on nested KVM, with the agent of commit `653026b`, which is 1.4.0. The last ran on two machines of boxd, of 8 and 2 processors, with virtax 0.1.23, the image 1.1.0, and a small store of our own as the storage that virtax wants both to share.

| | What it does | Result |
|---|---|---|
| [`machines`](https://github.com/agadape/virtax-hackathon/actions/runs/52761331789) | 76 cases on real machines, each with a source and three copies: Node 20 to 26, Python 3.9 to 3.15 and numpy, Bun, Chromium, .NET, Go, C++, Ruby, PHP, Rust, Java 8 to 25, threads and child processes that come and go, five threads that do nothing but call `randomBytes`, PostgreSQL and MySQL while they write to the disk without a rest, 4 GiB of memory, a machine so slow that its copies must finish the search, RSA keys being made, Deno, Bun and .NET started anew where the agent cannot repair them, SSH servers with and without an identity of their own, and what must be refused | 76 of 76 as expected. In 66 cases with the agent none of 6,519,978 values was copied. In the three with Bun only `Math.random()` was, of which the agent warned. In two more it was told to leave the generators of Python and of Ruby as they were, and did, and in two more to leave the machine-id and SSH keys, to show that they are copied then. In the three cases without the agent 27,443 of 41,905 were |
| [`soak`](https://github.com/agadape/virtax-hackathon/actions/runs/52771678202) | holds, reads, repairs and lets go a running program in a container, thousands of times. Many of the programs never pause: they make values, keys or writes to the disk all the time. The program must not crash, its data must stay whole, and no value may come twice | 121 of 121 jobs, 183,476 rounds with 98 million values, no repair lost, no copy refused |
| [`broken.mjs`](../test/broken.mjs), in the same run | takes 46 of the agent's precautions out, one at a time, and runs the tests that ought to notice | all 46 noticed. A test that passes without what it tests would prove nothing |
| [`check`](https://github.com/agadape/virtax-hackathon/actions/runs/52761331860), [`census`](https://github.com/agadape/virtax-hackathon/actions/runs/52761331527) | what copies of [popular images and of plain runtimes](programs.md) have in common, also where they are started anew | 26 of 26 jobs, one of them at its second try: virtax had hung while it was installed |
| [`survey`](https://github.com/agadape/virtax-hackathon/actions/runs/52761331333) | what the agent says of 42 popular images | all of them went on running, and no repair failed |
| [`prove`](https://github.com/agadape/virtax-hackathon/actions/runs/52761331353) | all of it from nothing, as [the README](../README.md#prove-it) says | proven, as in 22 of the 23 runs before it. In the other the agent already knew the Bun that the script had for one it must refuse. One of the 23 was [with 8 GB of the runner's memory taken away](https://github.com/agadape/virtax-hackathon/actions/runs/52336837278) |
| [`setup`](https://github.com/agadape/virtax-hackathon/actions/runs/52761331581) | `setup.sh` on computers that lack something: KVM, memory, disk, `sudo`, SSH, a new enough Node or kernel, an x86-64 processor, a free port | refused with the reason in all 11 cases, and it worked once the computer had it all |
| [`two-servers`](../test/two-servers/result.txt) | copies on another server than the snapshot was taken on, for Redis, Node, Tomcat, PostgreSQL and MySQL. Then again after the source moved to the other server while it ran, and after it slept and woke on the first | no value copied with the agent, all copied that were expected to be without it |

One good run says little about what is rare, so the same things are done many times. That found most of what was wrong with the agent: a write into the memory of a thread that had just ended, a `Math.random` seed that one time in 32,768 was taken for something else, functions that make keys in Node 20, 22 and 24 which the agent did not see, the generator of Java's that was taken for idle while a thread was in it, a table of Go's that was taken to begin one number too early, and something in Bun that looked like its store of bytes. After each of the last two the program crashed. And two times in 1,888 the agent missed one of Ruby's tables and said nothing, most likely because Ruby was making it anew just then.

## What it costs

In the 73 of those cases that have the agent:

| | Median | Longest |
|---|---|---|
| to freeze the application | 3 ms | 28 ms, for a PostgreSQL that writes to its disk without a rest. In the run before it a MySQL that does the same took 2.9 s: a process that waits for the disk cannot be stopped before it has its answer |
| to look through its memory | 60 ms | 4.0 s, with 4 GiB in use. Soon after another snapshot 21 s, see below |
| in a copy, to wait for the kernel | 3 ms | 23 ms |
| in a copy, to repair | 37 ms | 0.4 s, and up to 0.6 s more to make other SSH host keys, if asked to |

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
