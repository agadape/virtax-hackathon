# As keys.js, in a program that has no frames on its stack that tell who called
# whom: with Python's own OpenSSL, or the one that the package cryptography brings.
import ctypes, os, ssl, time
try: from cryptography.hazmat.primitives.asymmetric import rsa
except ImportError: rsa = None
crypto = ctypes.CDLL(next(l.split()[-1] for l in open("/proc/self/maps") if "libcrypto" in l))
crypto.EVP_PKEY_Q_keygen.restype = ctypes.c_void_p
crypto.EVP_PKEY_free.argtypes = [ctypes.c_void_p]
crypto.i2d_PUBKEY.argtypes = [ctypes.c_void_p, ctypes.c_void_p]
def make():
    if rsa: return rsa.generate_private_key(65537, 2048)
    return crypto.EVP_PKEY_Q_keygen(None, None, b"RSA", ctypes.c_size_t(2048))
def modulus(key):
    if rsa: return "%0512x" % key.public_key().public_numbers().n
    der = ctypes.create_string_buffer(400)
    crypto.i2d_PUBKEY(key, ctypes.byref(ctypes.c_void_p(ctypes.addressof(der))))
    crypto.EVP_PKEY_free(key)
    return der.raw[33:289].hex() # what comes before says that it is a key, and how long the modulus is
ticks = os.open("/tmp/ticks", os.O_CREAT | os.O_WRONLY | os.O_APPEND)
n = 0
while True:
    begins, made = f"main.begins {int(time.time() * 1000)} {n}\n".encode(), f"main.made - {n}\n".encode()
    os.write(ticks, begins)
    key = make()
    os.write(ticks, made)
    os.write(ticks, f"main.rsaKey {modulus(key)} {n}\n".encode())
    n += 1
    time.sleep(0.1)
