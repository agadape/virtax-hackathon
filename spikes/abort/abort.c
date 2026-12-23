// Says who called abort(), and with what errno, before it does.
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/syscall.h>
#include <unistd.h>

static char maps[1 << 20];

void abort(void) {
	int saved = errno, fd = open("/proc/self/maps", O_RDONLY), n = 0, r;
	while ((r = read(fd, maps + n, sizeof maps - 1 - n)) > 0) n += r;
	uintptr_t *sp = __builtin_frame_address(0), top = 0, base = 0, code = 0, end = 0;
	for (char *line = strtok(maps, "\n"); line; line = strtok(0, "\n")) {
		uintptr_t from, to;
		char mode[8] = "", path[256] = "";
		sscanf(line, "%lx-%lx %7s %*s %*s %*s %255s", &from, &to, mode, path);
		if (strstr(path, "/bin/node")) {
			if (!base) base = from;
			if (mode[2] == 'x') { if (!code) code = from; end = to; }
		}
		if ((uintptr_t) sp >= from && (uintptr_t) sp < to) top = to;
	}
	dprintf(2, "ABORT errno=%d (%s) process=%d thread=%ld base=%lx called from %lx stack", saved, strerror(saved),
		getpid(), syscall(SYS_gettid), base, (uintptr_t) __builtin_return_address(0));
	for (int i = 0; i < 2000 && (uintptr_t) (sp + i) < top; i++)
		if (sp[i] >= code && sp[i] < end) dprintf(2, " %lx", sp[i]);
	dprintf(2, "\n");
	signal(SIGABRT, SIG_DFL);
	raise(SIGABRT);
	_exit(134);
}
