package main

import (
	"net"
	"testing"
	"unsafe"
)

func TestUnicastRowLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("MIB_UNICASTIPADDRESS_ROW layout is checked for 64-bit Windows")
	}
	if got := unsafe.Sizeof(mibUnicastIPAddressRow{}); got != 80 {
		t.Fatalf("MIB_UNICASTIPADDRESS_ROW size = %d, want 80", got)
	}
	checks := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"Address", unsafe.Offsetof((mibUnicastIPAddressRow{}).Address), 0},
		{"InterfaceLuid", unsafe.Offsetof((mibUnicastIPAddressRow{}).InterfaceLuid), 32},
		{"InterfaceIndex", unsafe.Offsetof((mibUnicastIPAddressRow{}).InterfaceIndex), 40},
		{"PrefixOrigin", unsafe.Offsetof((mibUnicastIPAddressRow{}).PrefixOrigin), 44},
		{"SuffixOrigin", unsafe.Offsetof((mibUnicastIPAddressRow{}).SuffixOrigin), 48},
		{"ValidLifetime", unsafe.Offsetof((mibUnicastIPAddressRow{}).ValidLifetime), 52},
		{"PreferredLifetime", unsafe.Offsetof((mibUnicastIPAddressRow{}).PreferredLifetime), 56},
		{"OnLinkPrefixLength", unsafe.Offsetof((mibUnicastIPAddressRow{}).OnLinkPrefixLength), 60},
		{"DadState", unsafe.Offsetof((mibUnicastIPAddressRow{}).DadState), 64},
		{"CreationTimeStamp", unsafe.Offsetof((mibUnicastIPAddressRow{}).CreationTimeStamp), 72},
	}
	for _, check := range checks {
		if check.got != check.want {
			t.Errorf("%s offset = %d, want %d", check.name, check.got, check.want)
		}
	}
	if unsafe.Alignof(unicastRowBuffer{}) < 8 {
		t.Fatalf("unicastRowBuffer alignment = %d, want >= 8", unsafe.Alignof(unicastRowBuffer{}))
	}
}

func TestIPv4Sockaddr(t *testing.T) {
	addr := ipv4Sockaddr(net.ParseIP(localAliasIP))
	if addr[0] != afInet || addr[1] != 0 {
		t.Fatalf("family = %d:%d, want %d:0", addr[0], addr[1], afInet)
	}
	if got := net.IP(addr[4:8]).String(); got != localAliasIP {
		t.Fatalf("address = %s, want %s", got, localAliasIP)
	}
}

func TestInitializeUnicastRowDoesNotOverrunBuffer(t *testing.T) {
	var probe struct {
		buffer unicastRowBuffer
		canary [32]byte
	}
	for i := range probe.canary {
		probe.canary[i] = 0xA5
	}
	if err := initializeUnicastRow(probe.buffer.row()); err != nil {
		t.Fatalf("InitializeUnicastIpAddressEntry failed: %v", err)
	}
	for i, value := range probe.canary {
		if value != 0xA5 {
			t.Fatalf("InitializeUnicastIpAddressEntry wrote beyond the 128-byte buffer at +%d", i)
		}
	}
}

type fakeInterfaceAddr string

func (a fakeInterfaceAddr) Network() string { return "ipv4" }
func (a fakeInterfaceAddr) String() string  { return string(a) }

func TestFindAliasReportsOwningInterfaceAndLoopback(t *testing.T) {
	views := []interfaceView{
		{index: 12, flags: net.FlagUp, addrs: []net.Addr{fakeInterfaceAddr("192.168.1.10/24")}},
		{index: 1, flags: net.FlagUp | net.FlagLoopback, addrs: []net.Addr{fakeInterfaceAddr("127.0.0.1/8")}},
	}
	state := findAliasState(views)
	if state.found || state.index != 0 || state.loopback {
		t.Fatalf("unexpected state: %#v", state)
	}
	views[0].addrs = append(views[0].addrs, fakeInterfaceAddr(localAliasIP+"/32"))
	state = findAliasState(views)
	if !state.found || state.index != 12 || state.loopback {
		t.Fatalf("physical alias must not be considered loopback: %#v", state)
	}
	views[0].addrs = views[0].addrs[:1]
	views[1].addrs = append(views[1].addrs, fakeInterfaceAddr(localAliasIP+"/32"))
	state = findAliasState(views)
	if !state.found || state.index != 1 || !state.loopback {
		t.Fatalf("loopback alias not identified: %#v", state)
	}
}

func TestAliasLeaseRequiresExactLoopbackOwnership(t *testing.T) {
	lease := localAliasLease{Address: localAliasIP, InterfaceIndex: 1, Created: 1234}
	if localAliasLeaseMatches(aliasState{}, lease) {
		t.Fatal("absent alias must not match a lease")
	}
	if localAliasLeaseMatches(aliasState{found: true, index: 1, loopback: false}, lease) {
		t.Fatal("non-loopback alias must not match a lease")
	}
	if localAliasLeaseMatches(aliasState{found: true, index: 2, loopback: true, created: 1234}, lease) {
		t.Fatal("different interface must not match a lease")
	}
	if localAliasLeaseMatches(aliasState{found: true, index: 1, loopback: true, created: 9999}, lease) {
		t.Fatal("foreign replacement must not match a lease")
	}
	if !localAliasLeaseMatches(aliasState{found: true, index: 1, loopback: true, created: 1234}, lease) {
		t.Fatal("owned loopback alias should match")
	}
}
