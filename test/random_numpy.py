# Keeps numpy's older generators busy and writes what they give: see programs.sh.
import time
import numpy as np
own, ticks = np.random.RandomState(), open("/tmp/ticks", "a", buffering=1)
new = np.random.Generator(np.random.MT19937())
while True:
    for n in range(20):
        ticks.write(f"1.numpy {np.random.bytes(16).hex()}\n1.own {own.bytes(16).hex()}\n1.new {new.bytes(16).hex()}\n")
    time.sleep(0.002)
