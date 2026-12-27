// Takes values from Java's generators, and gives new ones to whoever reads
// /tmp/values. With an argument it keeps them busy, and writes some of what it gets
// to /tmp/ticks: each line is a generator, a value and the tick it was made in, see
// app.js. All that the busiest gives goes round and round in the file /tmp/ring.
import java.io.*;
import java.nio.*;
import java.nio.channels.FileChannel;
import java.security.*;
import java.security.interfaces.ECPrivateKey;
import java.util.*;
import java.util.concurrent.*;

public class Random {
  static String hex(byte[] b) { return String.format("%0" + 2 * b.length + "x", new java.math.BigInteger(1, b)); }
  static String hex(SecureRandom from) { byte[] b = new byte[16]; from.nextBytes(b); return hex(b); }
  static SecureRandom one(String name) { // Java 8 has no DRBG
    try { return SecureRandom.getInstance(name); } catch (NoSuchAlgorithmException e) { return null; }
  }

  static FileOutputStream ticks;
  interface Work { void turn(long i, StringBuilder line) throws Exception; }
  static void busy(String name, Work work) {
    new Thread(() -> {
      try {
        for (long i = 0; ; i++) {
          ticks.write((name + ".begins " + System.currentTimeMillis() + " " + i + "\n").getBytes());
          StringBuilder line = new StringBuilder();
          work.turn(i, line);
          if (line.length() > 0) ticks.write(line.toString().getBytes());
          Thread.sleep(1);
        }
      } catch (Throwable e) { e.printStackTrace(); }
    }, name).start();
  }

  static byte[] sha1(int of, int time) throws Exception {
    return MessageDigest.getInstance("SHA").digest((of + " " + time).getBytes());
  }

  static void allBusy() throws Exception {
    ticks = new FileOutputStream("/tmp/ticks", true);
    final SecureRandom secure = new SecureRandom(), sha = one("SHA1PRNG"), drbg = one("DRBG");
    busy("main", (i, line) -> {
      for (int n = 0; n < 5; n++) line.append("main.SecureRandom " + hex(secure) + " " + i + "\nmain.UUID " + UUID.randomUUID() + " " + i + "\n");
      if (drbg != null) line.append("main.DRBG " + hex(drbg) + " " + i + "\n");
      line.append("main.Math.random " + Math.random() + " " + i + "\n");
    });
    final int size = 1 << 20;
    final MappedByteBuffer ring = new RandomAccessFile("/tmp/ring", "rw").getChannel().map(FileChannel.MapMode.READ_WRITE, 0, 8 + size);
    ring.order(ByteOrder.LITTLE_ENDIAN);
    final int[] at = {0};
    busy("hot", (i, line) -> {
      byte[] b = new byte[20]; // as many as SHA-1 gives at a time
      for (int n = 0; n < 2000; n++) {
        sha.nextBytes(b);
        if (at[0] + b.length > size) at[0] = 0;
        ring.position(8 + at[0]);
        ring.put(b);
        ring.putLong(0, at[0] += b.length);
      }
      if (i % 20 == 0) line.append("hot.SHA1PRNG " + hex(sha) + " " + i + "\n");
    });
    // As Tomcat does it: who needs an id takes one that is free, or a new one.
    final Queue<SecureRandom> pool = new ConcurrentLinkedQueue<>();
    for (int t = 0; t < 3; t++) {
      final String name = "pool" + t;
      busy(name, (i, line) -> {
        SecureRandom r = pool.poll();
        if (r == null || i % 7 == 0) r = one("SHA1PRNG");
        String id = hex(r);
        if (i % 7 != 3) pool.add(r);
        if (i % 5 == 0) line.append(name + ".session " + id + " " + i + "\n");
      });
    }
    // What is as long as the state of a SHA1PRNG and must never be taken for it.
    final byte[][] hashes = new byte[100000][];
    final int[] times = new int[hashes.length];
    for (int n = 0; n < hashes.length; n++) hashes[n] = sha1(n, 0);
    busy("data", (i, line) -> {
      for (int n = 0; n < 300; n++) { int one = ThreadLocalRandom.current().nextInt(hashes.length); hashes[one] = sha1(one, ++times[one]); }
      if (i % 200 != 0) return;
      int broken = 0;
      for (int n = 0; n < hashes.length; n++) if (!Arrays.equals(hashes[n], sha1(n, times[n]))) broken++;
      line.append("data.data " + (broken == 0 ? "whole" : broken + "-broken") + " " + i + "\n");
    });
  }

  public static void main(String[] given) throws Exception {
    if (given.length > 0) { allBusy(); return; }
    SecureRandom secure = new SecureRandom(), sha = one("SHA1PRNG"), drbg = one("DRBG"), unused;
    java.util.Random random = new java.util.Random();
    KeyPairGenerator ec = KeyPairGenerator.getInstance("EC");
    ec.initialize(256);
    for (;;) {
      unused = one("SHA1PRNG");
      Map<String, Object> all = new LinkedHashMap<>();
      try (PrintStream to = new PrintStream(new FileOutputStream("/tmp/values"))) { // waits for a reader
        all.put("SecureRandom", hex(secure));
        all.put("UUID.randomUUID", UUID.randomUUID());
        all.put("EC private key", ((ECPrivateKey) ec.generateKeyPair().getPrivate()).getS().toString(16));
        all.put("SHA1PRNG", hex(sha));
        all.put("first of SHA1PRNG", hex(unused));
        if (drbg != null) all.put("DRBG", hex(drbg));
        all.put("Math.random", Math.random());
        all.put("new Random()", random.nextLong());
        all.put("ThreadLocalRandom", ThreadLocalRandom.current().nextLong());
        StringJoiner line = new StringJoiner(",", "{", "}");
        all.forEach((name, value) -> line.add("\"" + name + "\":\"" + value + "\""));
        to.println(line);
      }
      Thread.sleep(100);
    }
  }
}
