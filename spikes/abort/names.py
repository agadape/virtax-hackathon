# Gives the addresses of an ABORT line the names of the functions they are in.
import bisect, subprocess, sys
node, lines = sys.argv[1], sys.stdin.read().splitlines()
fixed = "EXEC" in subprocess.run(["readelf", "-h", node], capture_output=True, text=True).stdout
symbols = []
for line in subprocess.run(["nm", "-nC", node], capture_output=True, text=True).stdout.splitlines():
    f = line.split(" ", 2)
    if len(f) == 3 and f[0]: symbols.append((int(f[0], 16), f[2][2:] if f[2][1:2] == " " else f[2]))
starts = [s[0] for s in symbols]
def name(address, base):
    a = address - (0 if fixed else base)
    i = bisect.bisect_right(starts, a) - 1
    return f"{symbols[i][1][:90]}+{a - symbols[i][0]:#x}" if i >= 0 else hex(a)
for line in lines:
    if "ABORT" not in line: continue
    line = line[line.index("ABORT"):]
    base = int(line.split("base=")[1].split()[0], 16)
    caller = int(line.split("called from ")[1].split()[0], 16)
    print("NAMED", line.split(" base=")[0], "called from", name(caller, base))
    for a in line.split(" stack")[1].split()[:40]: print("NAMED     ", name(int(a, 16), base))
