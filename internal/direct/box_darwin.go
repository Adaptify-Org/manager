package direct

import "golang.org/x/sys/unix"

func (b *boxInfo) platform() {
	if n, err := unix.SysctlUint64("hw.memsize"); err == nil && n > 0 {
		b.RAM = boxSize(n)
	}
}
