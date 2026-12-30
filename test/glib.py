# Takes numbers of GLib's own Mersenne Twister, of the one that all of a program shares
# and of two that it made for itself, and writes them as programs.sh does.
import ctypes, time
from ctypes.util import find_library

glib = ctypes.CDLL(find_library("glib-2.0") or "libglib-2.0.so.0")
glib.g_rand_new.restype = ctypes.c_void_p
glib.g_rand_int.argtypes = [ctypes.c_void_p]
glib.g_random_int.restype = glib.g_rand_int.restype = ctypes.c_uint32
own = [glib.g_rand_new(), glib.g_rand_new()]
takes = {"shared": glib.g_random_int, "own": lambda: glib.g_rand_int(own[0]), "idle": lambda: glib.g_rand_int(own[1])}
with open("/tmp/ticks", "a", buffering=1) as ticks:
    turn = 0
    while True:
        turn += 1
        for name, take in takes.items():
            if name != "idle" or turn % 50 == 0:
                ticks.write(f"1.{name} " + "".join(f"{take():08x}" for _ in range(4)) + "\n")
        time.sleep(0.0005)
