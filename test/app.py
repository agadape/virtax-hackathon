import ctypes, random, ssl, threading, time
crypto = ctypes.CDLL(None) if hasattr(ctypes.CDLL(None), "RAND_priv_bytes") else ctypes.CDLL(next(l.split()[-1] for l in open("/proc/self/maps") if "libcrypto" in l))
def private():
    b = ctypes.create_string_buffer(8)
    if hasattr(crypto, "RAND_priv_bytes"): crypto.RAND_priv_bytes(b, 8)
    return b.raw.hex()
lists = [[random.getrandbits(32) for _ in range(624)] for _ in range(50)]
was = hash(str(lists))
def run(me):
    own = random.Random(); i = 0
    while True:
        out = [("RAND_bytes", ssl.RAND_bytes(8).hex()), ("RAND_priv_bytes", private()), ("random", random.random()), ("Random()", own.random())]
        if i % 20 == 0: out.append(("data", "whole" if hash(str(lists)) == was else "BROKEN"))
        i += 1
        with open("/tmp/ticks", "a") as f: f.write("".join(f"{me}.{k} {v}\n" for k, v in out))
        time.sleep(0.02)
for n in (1, 2): threading.Thread(target=run, args=(f"thread{n}",), daemon=True).start()
run("main")
