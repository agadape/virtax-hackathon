# Keeps numpy's older generators busy and writes what they give: see programs.sh.
import itertools
import time
import numpy as np
own, ticks = np.random.RandomState(), open("/tmp/ticks", "a", buffering=1)
new = np.random.Generator(np.random.MT19937())
for tick in itertools.count():
    ticks.write(f"numpy.begins {time.time_ns() // 10**6} {tick}\n")
    for n in range(20):
        ticks.write(f"numpy.global {np.random.bytes(16).hex()} {tick}\nnumpy.own {own.bytes(16).hex()} {tick}\nnumpy.new {new.bytes(16).hex()} {tick}\n")
    time.sleep(0.002)
