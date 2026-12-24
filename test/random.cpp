// Takes values from the generators of the C library, or with TWISTER from one of
// C++, as most programs do that seed them with the time. It gives new ones to
// whoever reads /tmp/values, and with an argument it writes them to /tmp/ticks
// all the time, as programs.sh wants them.
#include <cstdio>
#include <cstdlib>
#include <ctime>
#include <random>
#include <sys/stat.h>
#include <unistd.h>

int main(int given, char **) {
  long now = time(nullptr) * 1000003 + clock() * 31 + getpid();
#ifdef TWISTER
  std::mt19937_64 twister(now);
#endif
  srandom(now), srand48(now);
#ifndef __GLIBC__ // there rand() goes on with what random() has
  srand(now);
#endif
  if (given == 1) mkfifo("/tmp/values", 0666);
  for (;;) {
    FILE *to = given > 1 ? fopen("/tmp/ticks", "a") : fopen("/tmp/values", "w"); // waits for a reader
    if (!to) return 1;
    const char *line = given > 1 ? "1.%s %08lx%08lx%08lx\n" : "%s %08lx%08lx%08lx\n";
    for (int n = 0; n < (given > 1 ? 10 : 1); n++) {
#ifdef TWISTER
      unsigned long long a = twister();
      fprintf(to, line, "twister", (long)(a >> 32), (long)(a & 0xFFFFFFFF), (long)(twister() >> 32));
#else
      long a = random(), b = random(), c = rand(), d = rand(), e = lrand48(), f = lrand48();
      fprintf(to, line, "random", a, b, random());
      fprintf(to, line, "rand", c, d, (long)rand());
      fprintf(to, line, "lrand48", e, f, lrand48());
#endif
    }
    fclose(to);
    usleep(given > 1 ? 5000 : 100000); // so that a reader gets the values of one time
  }
}
