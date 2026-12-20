package direct

import "testing"

func TestBoxCgroupLimits(t *testing.T) {
	files := map[string]string{"a/b/memory.max": "max", "a/memory.max": "8589934592", "memory.max": "17179869184", "memory.swap.max": "0", "a/b/cpu.max": "150000 100000", "a/cpu.max": "400000 100000", "cpu.max": "max 100000"}
	read := func(name string) string { return files[name] }
	var b boxInfo
	b.cgroupLimits("0::/a/b\n", read)
	if b.Memory != "8 GiB" || b.Swap != "0 B" || b.Quota != 1.5 {
		t.Fatal(b)
	}
	var root boxInfo
	root.cgroupLimits("0::/\n", read)
	if root.Memory != "16 GiB" || root.Quota != 0 || root.Swap != "0 B" {
		t.Fatal(root)
	}
	for _, group := range []string{"", "1:memory:/x", "0::/../../outside", "0:://x"} {
		var invalid boxInfo
		invalid.cgroupLimits(group, func(string) string { t.Fatal("unexpected read"); return "" })
	}
	var missing boxInfo
	missing.cgroupLimits("0::/", func(string) string { return "10 0" })
	if missing.Memory != "" || missing.Swap != "" || missing.Quota != 0 {
		t.Fatal(missing)
	}
}

func TestBoxNoHostSwap(t *testing.T) {
	b := boxInfo{Swap: "8 GiB"}
	b.checkSwap("SwapFree: 0 kB\nSwapTotal: 1024 kB\n")
	if b.Swap != "8 GiB" {
		t.Fatal(b)
	}
	b.checkSwap("SwapTotal:    0 kB\n")
	if b.Swap != "0 B" {
		t.Fatal(b)
	}
}
