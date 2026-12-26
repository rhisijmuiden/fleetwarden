package appliance

import (
	"bytes"
	"fmt"
	"testing"
)

// scaleDpkgStatus is a dpkg status file like a full Debian server: n
// installed packages with the Description and Conffiles blocks dpkg keeps.
func scaleDpkgStatus(n int) []byte {
	var b bytes.Buffer
	for i := range n {
		src := i * 2 / 5
		fmt.Fprintf(&b, "Package: pkg%04d\nStatus: install ok installed\nPriority: optional\nSection: libs\nInstalled-Size: %d\n", i, 100+i)
		fmt.Fprintf(&b, "Maintainer: Debian Maintainers <maint%d@lists.debian.org>\nArchitecture: amd64\nMulti-Arch: same\n", src)
		if i%5 != 0 {
			fmt.Fprintf(&b, "Source: src%04d (1.%d-1)\n", src, src%7)
		}
		fmt.Fprintf(&b, "Version: 1.%d-1+b1\nDepends: libc6 (>= 2.34), zlib1g (>= 1:1.2.0)\n", src%7)
		fmt.Fprintf(&b, "Description: package number %d\n", i)
		for l := range 8 {
			fmt.Fprintf(&b, " This is line %d of the long description of a package that dpkg keeps in its status file.\n", l)
		}
		b.WriteString("Conffiles:\n /etc/pkg/a.conf 0123456789abcdef0123456789abcdef\n /etc/pkg/b.conf 0123456789abcdef0123456789abcdef\n\n")
	}
	return b.Bytes()
}

func BenchmarkParseDpkgStatus(b *testing.B) {
	raw := scaleDpkgStatus(2000)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		pkgs, err := ParseDpkgStatus(bytes.NewReader(raw))
		if err != nil || len(pkgs) != 2000 {
			b.Fatal(len(pkgs), err)
		}
	}
}
