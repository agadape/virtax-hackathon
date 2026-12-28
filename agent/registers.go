package main

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	ptraceGetRegSet = 0x4204
	ptraceSeize     = 0x4206
	ptraceInterrupt = 0x4207
	eventStop       = 128
	waitAll         = 0x40000000 // __WALL: also for threads
)

// registers are what a frozen thread has in its registers, also in the wide ones,
// where a compiler may put what it has no other room for. The kernel tells that only
// to a debugger. The thread does not notice: it goes from one stop to another and back.
func registers(tid int) (words []uint64, err error) {
	runtime.LockOSThread() // only this thread is the debugger then
	defer runtime.UnlockOSThread()
	ask := func(request, address, data uintptr) error {
		if _, _, e := syscall.Syscall6(syscall.SYS_PTRACE, request, uintptr(tid), address, data, 0, 0); e != 0 {
			return e
		}
		return nil
	}
	if err := ask(ptraceSeize, 0, 0); err != nil {
		return nil, err
	}
	if err := ask(ptraceInterrupt, 0, 0); err != nil {
		return nil, err
	}
	var status syscall.WaitStatus
	for start := time.Now(); ; time.Sleep(20 * time.Microsecond) {
		if got, err := syscall.Wait4(tid, &status, waitAll|syscall.WNOHANG, nil); err != nil && err != syscall.EINTR {
			return nil, err
		} else if got == tid {
			break
		}
		if time.Since(start) > 50*time.Millisecond {
			return nil, fmt.Errorf("thread %d does not stop", tid)
		}
	}
	if !status.Stopped() {
		return nil, errEnded
	}
	for _, set := range []uintptr{1, 2} { // NT_PRSTATUS, NT_PRFPREG
		b := make([]byte, 1024)
		part := syscall.Iovec{Base: &b[0], Len: uint64(len(b))}
		if _, _, e := syscall.Syscall6(syscall.SYS_PTRACE, ptraceGetRegSet, uintptr(tid), set, uintptr(unsafe.Pointer(&part)), 0, 0); e != 0 {
			err = e
			break
		}
		for b = b[:part.Len]; len(b) >= 8; b = b[8:] {
			words = append(words, binary.LittleEndian.Uint64(b))
		}
	}
	signal := uintptr(0) // one that was on its way must arrive
	if status>>16 != eventStop {
		signal = uintptr(status.StopSignal())
	}
	if let := ask(syscall.PTRACE_DETACH, 0, signal); err == nil {
		err = let
	}
	return
}

// settled waits until those that were asked are back where they were stopped.
func settled() bool {
	for start := time.Now(); time.Since(start) < 50*time.Millisecond; time.Sleep(20 * time.Microsecond) {
		if frozen() {
			return true
		}
	}
	return false
}
