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

  // Java moves what it keeps, and puts other things where that was. So here are
  // generators that nobody keeps for long, and the same kind of object that counts, or
  // remembers a time. None of these may ever change by itself.
  static void counts() {
    final java.util.concurrent.atomic.AtomicLong[] all = new java.util.concurrent.atomic.AtomicLong[50000];
    final long[] must = new long[all.length];
    final java.util.Random[] mine = new java.util.Random[2000];
    final long base = System.nanoTime();
    for (int n = 0; n < all.length; n++) all[n] = new java.util.concurrent.atomic.AtomicLong();
    for (int n = 0; n < mine.length; n++) mine[n] = new java.util.Random();
    busy("counts", (i, line) -> {
      for (int n = 0; n < 500; n++) {
        int one = (int) (Math.random() * all.length), other = (int) (Math.random() * mine.length);
        long to = n % 3 == 0 ? must[one] + 1 : n % 3 == 1 ? System.nanoTime() : System.currentTimeMillis();
        if (n % 5 == 0) all[one] = new java.util.concurrent.atomic.AtomicLong(must[one]);
        if (!all[one].compareAndSet(must[one], to)) line.append("counts.data changed-" + must[one] + " " + i + "\n");
        must[one] = all[one].get();
        if (n % 7 == 0) mine[other] = new java.util.Random();
        if (n % 100 == 0) line.append("counts.nextLong " + mine[other].nextLong() + " " + i + "\n");
      }
      if (i % 100 != 0) return;
      int broken = 0;
      for (int n = 0; n < all.length; n++) if (all[n].get() != must[n]) broken++;
      line.append("counts.data " + (broken == 0 ? "whole" : broken + "-broken") + " " + i + "\n");
    });
  }

  static void plays() {
    final SplittableRandom split = new SplittableRandom();
    final java.util.Random one = new java.util.Random();
    counts();
    busy("plays", (i, line) -> {
      line.append("plays.new-Random " + new java.util.Random().nextLong() + " " + i + "\n");
      line.append("plays.gaussian " + one.nextGaussian() + " " + i + "\n");
      line.append("plays.ThreadLocalRandom " + ThreadLocalRandom.current().nextLong() + " " + i + "\n");
      line.append("plays.SplittableRandom " + split.nextLong() + " " + i + "\n");
      line.append("plays.new-SplittableRandom " + new SplittableRandom().nextLong() + " " + i + "\n");
      final String[] of = {""};
      Thread t = new Thread(() -> of[0] = "" + ThreadLocalRandom.current().nextLong());
      t.start(); t.join();
      line.append("plays.ThreadLocalRandom-of-a-new-thread " + of[0] + " " + i + "\n");
    });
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
      byte[] b = new byte[100]; // so that it is often in the middle of giving some
      for (int n = 0; n < 400; n++) {
        sha.nextBytes(b);
        if (at[0] + b.length > size) at[0] = 0;
        ring.position(8 + at[0]);
        ring.put(b);
        ring.putLong(0, at[0] += b.length);
      }
      if (i % 20 == 0) line.append("hot.SHA1PRNG " + hex(b) + " " + i + "\n");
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
    plays();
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
    SplittableRandom split = new SplittableRandom();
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
        all.put("SplittableRandom", split.nextLong());
        StringJoiner line = new StringJoiner(",", "{", "}");
        all.forEach((name, value) -> line.add("\"" + name + "\":\"" + value + "\""));
        to.println(line);
      }
      Thread.sleep(100);
    }
  }
}
