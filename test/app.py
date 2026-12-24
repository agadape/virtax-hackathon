import ctypes, os, random, ssl, threading, time
crypto = ctypes.CDLL(None) if hasattr(ctypes.CDLL(None), "RAND_priv_bytes") else ctypes.CDLL(next(l.split()[-1] for l in open("/proc/self/maps") if "libcrypto" in l))
def private():
    b = ctypes.create_string_buffer(8)
    if hasattr(crypto, "RAND_priv_bytes"): crypto.RAND_priv_bytes(b, 8)
    return b.raw.hex()
try: from cryptography.hazmat.primitives.asymmetric import ec # brings an OpenSSL of its own
except ImportError: ec = None
if "GNUTLS" in os.environ: # many programs bring it along and never use it
    gnutls = ctypes.CDLL("libgnutls.so.30")
    if os.environ["GNUTLS"] == "used": gnutls.gnutls_rnd(0, ctypes.create_string_buffer(16), 16)
if os.fork() == 0: os._exit(0) # nobody asks how it ended
late = "LATE" in os.environ
lists = [[random.getrandbits(32) for _ in range(624)] for _ in range(0 if late else 50)]
was = hash(str(lists))
# Each line is a generator, a value and the tick it was made in: see app.js.
def write(me, tick, out):
    with open("/tmp/ticks", "a") as f: f.write("".join(f"{me}.{k} {v} {tick}\n" for k, v in out))
def run(me):
    own = random.Random(); i = 0
    while late and not os.path.exists("/tmp/go"): time.sleep(0.02)
    while True:
        write(me, i, [("begins", int(time.time() * 1000))])
        out = [("RAND_bytes", ssl.RAND_bytes(8).hex()), ("RAND_priv_bytes", private()), ("random", random.random()), ("Random()", own.random())]
        if ec and i % 5 == 0: out.append(("cryptography", hex(ec.generate_private_key(ec.SECP256R1()).private_numbers().private_value)))
        if i % 20 == 0: out.append(("data", "whole" if hash(str(lists)) == was else "BROKEN"))
        write(me, i, out)
        i += 1
        time.sleep(0.02)
for n in (1, 2): threading.Thread(target=run, args=(f"thread{n}",), daemon=True).start()
run("main")
