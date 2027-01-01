# How forkaudit was tested, and what it costs

[Back to the README](../README.md)

## How it was tested

All but the last line ran on GitHub's free runners, with virtax 0.1.25 on nested KVM, with the agent of commit `608d2ce`, which is 1.4.1. `soak` ran again after a correction to that test itself, see below. The last ran on two machines of boxd, of 8 and 2 processors, with virtax 0.1.23, the image 1.1.0, and a small store of our own as the storage that virtax wants both to share.

virtax 0.1.27 changed how a copy's kernel takes fresh randomness. So on 1 January the same agent ran on virtax 0.1.29 too, and passed in all that uses virtax but `survey`: [`machines`](https://github.com/agadape/virtax-hackathon/actions/runs/53072750427), 76 of 76, [`prove`](https://github.com/agadape/virtax-hackathon/actions/runs/53072747212), [`check`](https://github.com/agadape/virtax-hackathon/actions/runs/53072754312), [`census`](https://github.com/agadape/virtax-hackathon/actions/runs/53072757470) and [`setup`](https://github.com/agadape/virtax-hackathon/actions/runs/53072761419). The run of `clones` below was on 0.1.29 as well.

| | What it does | Result |
|---|---|---|
| [`machines`](https://github.com/agadape/virtax-hackathon/actions/runs/52864992625) | 76 cases on real machines, each with a source and three copies: Node 20 to 26, Python 3.9 to 3.15 and numpy, Bun, Chromium, .NET, Go, C++, Ruby, PHP, Rust, Java 8 to 25, threads and child processes that come and go, five threads that do nothing but call `randomBytes`, PostgreSQL and MySQL while they write to the disk without a rest, 4 GiB of memory, a machine so slow that its copies must finish the search, RSA keys being made, Deno, Bun and .NET started anew where the agent cannot repair them, SSH servers with and without an identity of their own, and what must be refused | 76 of 76 as expected. In 66 cases with the agent none of 6,403,382 values was copied. In the three with Bun only `Math.random()` was, of which the agent warned. In two more it was told to leave the generators of Python and of Ruby as they were, and did, and in two more to leave the machine-id and SSH keys, to show that they are copied then. In the three cases without the agent 26,812 of 39,844 were |
| [`soak`](https://github.com/agadape/virtax-hackathon/actions/runs/52872354702) | holds, reads, repairs and lets go a running program in a container, thousands of times. Many of the programs never pause: they make values, keys or writes to the disk all the time. The program must not crash, its data must stay whole, and no value may come twice | 122 of 122 jobs, 187,920 rounds with 108 million values, no repair lost, no copy refused |
| [`clones`](https://github.com/agadape/virtax-hackathon/actions/runs/53074702111) | makes copy after copy of one running machine, for five hours on each of 20 runners: Redis, nginx, Tomcat, and a program in Node and one in Python. Each copy is asked at once, without waiting for the agent. Its values must be new, its processes must be those that were copied, and what was put in memory before the snapshot must still be there (nginx keeps nothing of that kind, so there only the processes tell). First, three copies without the agent must give copied values | 1,211,597 copies, 314,417,500 values, none twice. No copy failed or was refused |
| [`broken.mjs`](../test/broken.mjs), in the `soak` run | takes 55 of the agent's precautions out, one at a time, and runs the tests that ought to notice | all 55 noticed. A test that passes without what it tests would prove nothing |
| [`check`](https://github.com/agadape/virtax-hackathon/actions/runs/52864991368), [`census`](https://github.com/agadape/virtax-hackathon/actions/runs/52864992572) | what copies of [popular images and of plain runtimes](programs.md) have in common, also where they are started anew | 26 of 26 jobs |
| [`survey`](https://github.com/agadape/virtax-hackathon/actions/runs/52864992944) | what the agent says of 42 popular images | all of them went on running, and no repair failed |
| [`prove`](https://github.com/agadape/virtax-hackathon/actions/runs/52864991684) | all of it from nothing, as [the README](../README.md#prove-it) says | proven, as in 24 of the 25 runs before it. In the other the agent already knew the Bun that the script had for one it must refuse. One of the 25 was [with 8 GB of the runner's memory taken away](https://github.com/agadape/virtax-hackathon/actions/runs/52336837278) |
| [`setup`](https://github.com/agadape/virtax-hackathon/actions/runs/52864991951) | `setup.sh` on computers that lack something: KVM, memory, disk, `sudo`, SSH, a new enough Node or kernel, an x86-64 processor, a free port | refused with the reason in all 11 cases, and it worked once the computer had it all |
| [`two-servers`](../test/two-servers/result.txt) | copies on another server than the snapshot was taken on, for Redis, Node, Tomcat, PostgreSQL and MySQL. Then again after the source moved to the other server while it ran, and after it slept and woke on the first | no value copied with the agent, all copied that were expected to be without it |

One good run says little about what is rare, so the same things are done many times. That found most of what was wrong with the agent: a write into the memory of a thread that had just ended, a `Math.random` seed that one time in 32,768 was taken for something else, functions that make keys in Node 20, 22 and 24 which the agent did not see, the generator of Java's that was taken for idle while a thread was in it, a table of Go's that was taken to begin one number too early, and something in Bun that looked like its store of bytes. After each of the last two the program crashed. And two times in 1,888 the agent missed one of Ruby's tables and said nothing, most likely because Ruby was making it anew just then.

Before this run of `soak`, [another of the same agent](https://github.com/agadape/virtax-hackathon/actions/runs/52864991618/attempts/1) passed in 119 of 121 jobs. In one the agent had refused, 20 times of 44, a Bun that made RSA keys nearly all the time. That is [a limit it has](limits.md), and nothing was copied. The same job [28 times more](https://github.com/agadape/virtax-hackathon/actions/runs/52868401597), half of them with 1.4.0, had no refusal in 13,112 rounds. In the other job the test said that a repair was lost, and was wrong: undici, which is part of Node, says that none of its bytes is used, and only then takes new ones. The test had looked in between and had seen the old ones. [`refill.js`](../test/refill.js) makes that moment long. There [the old test was wrong 123 times, and the new one waits and sees that new bytes come, 109 times of 109](https://github.com/agadape/virtax-hackathon/actions/runs/52871971582). With an agent that does not repair undici it still fails.

## What it costs

In the 73 of those cases that have the agent:

| | Median | Longest |
|---|---|---|
| to freeze the application | 3 ms | 0.6 s, for a PostgreSQL that writes to its disk without a rest. All others took 10 ms at most, but in an earlier run a MySQL that does the same took 2.9 s: a process that waits for the disk cannot be stopped before it has its answer |
| to look through its memory | 62 ms | 2.5 s, with 4 GiB in use. Soon after another snapshot 20 s, see below |
| in a copy, to wait for the kernel | 2 ms | 8 ms |
| in a copy, to repair | 40 ms | 0.4 s, and up to 0.8 s more to make other SSH host keys, if asked to |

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
