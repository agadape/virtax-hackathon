/* Shares processors between machines (by VMM process), not between threads. */
#define BPF_NO_KFUNC_PROTOTYPES
#include "vmlinux.h"
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_tracing.h>
char _license[] SEC("license") = "GPL";
#define SLICE 2000000ULL
#define VMS 1
#define HOST 2
#define CPUS 64
s32 scx_bpf_create_dsq(u64 dsq, s32 node) __ksym;
s32 scx_bpf_select_cpu_dfl(struct task_struct *p, s32 prev, u64 flags, bool *idle) __ksym;
void scx_bpf_dsq_insert(struct task_struct *p, u64 dsq, u64 slice, u64 flags) __ksym;
void scx_bpf_dsq_insert_vtime(struct task_struct *p, u64 dsq, u64 slice, u64 vtime, u64 flags) __ksym;
bool scx_bpf_dsq_move_to_local(u64 dsq) __ksym;
void scx_bpf_kick_cpu(s32 cpu, u64 flags) __ksym;
u32 scx_bpf_nr_cpu_ids(void) __ksym;
struct running { u64 since, vtime; u32 vm; };
struct { __uint(type, BPF_MAP_TYPE_HASH); __uint(max_entries, 4096); __type(key, u32); __type(value, u64); } used SEC(".maps");
struct { __uint(type, BPF_MAP_TYPE_ARRAY); __uint(max_entries, CPUS); __type(key, u32); __type(value, struct running); } on SEC(".maps");
u64 now_v;
static bool vcpu(struct task_struct *p) { return !bpf_strncmp(p->comm, 11, "virtax-cpu-"); }
static u64 *account(u32 vm) {
	u64 *v = bpf_map_lookup_elem(&used, &vm);
	if (v) return v;
	u64 start = now_v;
	bpf_map_update_elem(&used, &vm, &start, BPF_NOEXIST);
	return bpf_map_lookup_elem(&used, &vm);
}
SEC("struct_ops/select_cpu") s32 BPF_PROG(fair_select, struct task_struct *p, s32 prev, u64 flags) {
	bool idle = false;
	s32 cpu = scx_bpf_select_cpu_dfl(p, prev, flags, &idle);
	if (idle) scx_bpf_dsq_insert(p, SCX_DSQ_LOCAL, SLICE, 0);
	return cpu;
}
SEC("struct_ops/enqueue") void BPF_PROG(fair_enqueue, struct task_struct *p, u64 flags) {
	if (!vcpu(p)) {
		if (p->nr_cpus_allowed == 1) scx_bpf_dsq_insert(p, SCX_DSQ_LOCAL, SLICE, flags | SCX_ENQ_PREEMPT);
		else scx_bpf_dsq_insert(p, HOST, SLICE, flags);
	}
	u64 mine = 0;
	if (vcpu(p)) {
		u64 *v = account(p->tgid);
		if (!v) { scx_bpf_dsq_insert(p, HOST, SLICE, flags); return; }
		if ((s64)(*v - (now_v - 2 * SLICE)) < 0) *v = now_v - 2 * SLICE;
		mine = *v;
		scx_bpf_dsq_insert_vtime(p, VMS, SLICE, mine, flags);
	}
	if (!(flags & SCX_ENQ_WAKEUP)) return;
	s32 worst = -1; u64 most = mine + SLICE / 2; u32 n = scx_bpf_nr_cpu_ids();
	for (u32 i = 0; i < CPUS && i < n; i++) {
		struct running *r = bpf_map_lookup_elem(&on, &i);
		if (r && r->vm && r->vm != p->tgid && r->vtime > most) { most = r->vtime; worst = i; }
	}
	if (worst >= 0) scx_bpf_kick_cpu(worst, SCX_KICK_PREEMPT);
}
SEC("struct_ops/dispatch") void BPF_PROG(fair_dispatch, s32 cpu, struct task_struct *prev) {
	if (!scx_bpf_dsq_move_to_local(HOST)) scx_bpf_dsq_move_to_local(VMS);
}
SEC("struct_ops/running") void BPF_PROG(fair_running, struct task_struct *p) {
	u32 cpu = bpf_get_smp_processor_id(); struct running *r = bpf_map_lookup_elem(&on, &cpu);
	if (!r) return;
	r->since = bpf_ktime_get_ns(); r->vm = 0;
	if (!vcpu(p)) return;
	u64 *v = account(p->tgid);
	if (!v) return;
	r->vtime = *v; r->vm = p->tgid;
	if ((s64)(*v - now_v) > 0) now_v = *v;
}
SEC("struct_ops/stopping") void BPF_PROG(fair_stopping, struct task_struct *p, bool runnable) {
	u32 cpu = bpf_get_smp_processor_id(); struct running *r = bpf_map_lookup_elem(&on, &cpu);
	if (!r || !r->vm) return;
	u64 *v = account(r->vm);
	if (v) __sync_fetch_and_add(v, bpf_ktime_get_ns() - r->since);
	r->vm = 0;
}
SEC("struct_ops.s/init") s32 BPF_PROG(fair_init) {
	s32 e = scx_bpf_create_dsq(VMS, -1);
	return e ? e : scx_bpf_create_dsq(HOST, -1);
}
SEC(".struct_ops.link") struct sched_ext_ops fair = {
	.select_cpu = (void *)fair_select, .enqueue = (void *)fair_enqueue, .dispatch = (void *)fair_dispatch,
	.running = (void *)fair_running, .stopping = (void *)fair_stopping, .init = (void *)fair_init,
	.timeout_ms = 10000U, .name = "fair" };
