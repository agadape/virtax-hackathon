// Keeps generators of C++'s busy, each in a thread of its own: on its stack, on the
// heap, and as a variable of the thread. Now and then each writes a value to
// /tmp/ticks, as programs.sh wants them.
#include <chrono>
#include <cstdio>
#include <memory>
#include <random>
#include <string>
#include <thread>
#include <vector>

template <class G> void busy(std::string name, G &one) {
  FILE *ticks = fopen("/tmp/ticks", "a");
  setvbuf(ticks, nullptr, _IOLBF, 0);
  unsigned long long all = 0;
  for (long turn = 0;; turn++) {
    auto now = std::chrono::system_clock::now().time_since_epoch();
    fprintf(ticks, "%s.begins %lld %ld\n", name.c_str(), static_cast<long long>(std::chrono::duration_cast<std::chrono::milliseconds>(now).count()), turn);
    for (int i = 0; i < 1000; i++) all ^= one();
    unsigned long long a = one(), b = one(), c = one(), d = one();
    fprintf(ticks, "%s.value %016llx%016llx%016llx%016llx %ld\n", name.c_str(), a, b, c, d, turn);
    if (all == 1) puts("odd");
    std::this_thread::sleep_for(std::chrono::microseconds(200 + turn * 7 % 300));
  }
}

int main() {
  std::random_device now;
  auto seed = [&] { return (static_cast<unsigned long long>(now()) << 32) ^ now(); };
  std::vector<std::thread> all;
  for (int i = 0; i < 2; i++) {
    std::string n = std::to_string(i);
    unsigned long long a = seed(), b = seed(), c = seed(), d = seed();
    all.emplace_back([=] { std::mt19937_64 one(a); busy("c-stack64-" + n, one); });
    all.emplace_back([=] { auto one = std::make_unique<std::mt19937_64>(b); busy("c-heap64-" + n, *one); });
    all.emplace_back([=] { std::mt19937 one(c); busy("c-stack32-" + n, one); });
    all.emplace_back([=] { thread_local std::mt19937 one; one.seed(d); busy("c-thread32-" + n, one); });
  }
  for (auto &one : all) one.join();
}
