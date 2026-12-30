# Looks for a short way through 120 towns by trying changes at random, and writes how
# long the way is by now to /tmp/out.
import math, random, time

chart = random.Random(1)  # the same towns each time, to compare
towns = [(chart.random(), chart.random()) for _ in range(120)]
far = lambda a, b: math.dist(towns[way[a % 120]], towns[way[b % 120]])
way = list(range(120))
length = sum(far(i, i + 1) for i in range(120))
steps = 900_000
with open("/tmp/out", "w", buffering=1) as out:
    for step in range(steps):
        i, j = sorted(random.sample(range(120), 2))
        if j - i < 119:  # turns the way between two towns around
            more = far(i - 1, j) + far(i, j + 1) - far(i - 1, i) - far(j, j + 1)
            if more < 0 or random.random() < math.exp(-more / (0.3 * 0.002 ** (step / steps))):
                way[i : j + 1] = reversed(way[i : j + 1])
                length += more
        if step % 10_000 == 0:
            print(f"{length:.4f}", file=out)
    print(f"{length:.4f}", file=out)
open("/tmp/done", "w").close()
time.sleep(99999)
