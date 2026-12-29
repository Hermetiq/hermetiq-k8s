//go:build linux

package runnernetwork

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/nftables"
	"github.com/google/nftables/expr"
	"golang.org/x/sys/unix"
)

const (
	modeLaunch               = "launch"
	modeLaunchSecurebits     = "launch-securebits"
	modeDenyNetAdmin         = "deny-net-admin"
	modeDenySetpcap          = "deny-setpcap"
	modeDenyLockedSecurebits = "deny-locked-securebits"

	actionUID = 65534
	// envTargets lists echo servers in another network namespace, as
	// comma-separated host:port pairs that serve both TCP and UDP.
	envTargets     = "RUNNER_NETWORK_TARGETS"
	envRequireIPv6 = "RUNNER_NETWORK_KERNEL_TEST_REQUIRE_IPV6"
	envEchoServer  = "RUNNER_NETWORK_ECHO_SERVER"
	// The reject rule answers IPv4 and UDP at once. An IPv6 TCP connect fails
	// at its first SYN retransmit, after about a second: the ICMPv6 error for
	// the first SYN arrives while connect() still holds the socket lock, so
	// the kernel only records it as a soft error. Reaching this timeout means
	// the rule did not answer at all, which is a failure.
	blockedTimeout   = 3 * time.Second
	reachableTimeout = 5 * time.Second
)

// These tests modify only their container's network namespace. Run them with
// hack/test-runner-network-kernel.sh, which starts an isolated container with
// NET_ADMIN, SETPCAP, KILL, SETUID and SETGID, plus an echo server for the
// packet checks in a second container.
func requireKernelTest(t *testing.T) {
	t.Helper()
	if os.Getenv("RUNNER_NETWORK_KERNEL_TEST") != "1" {
		t.Skip("requires an explicitly isolated Linux network namespace and startup capabilities")
	}
}

// kernelTargets returns the echo servers outside this network namespace.
// Missing targets fail the test rather than skip the packet checks.
func kernelTargets(t *testing.T) []string {
	t.Helper()
	var targets []string
	for target := range strings.SplitSeq(os.Getenv(envTargets), ",") {
		if target = strings.TrimSpace(target); target != "" {
			targets = append(targets, target)
		}
	}
	if len(targets) == 0 {
		t.Fatalf("%s must list echo servers in another network namespace; run hack/test-runner-network-kernel.sh", envTargets)
	}
	if os.Getenv(envRequireIPv6) == "1" && !slices.ContainsFunc(targets, isIPv6Target) {
		t.Fatalf("%s=%q has no IPv6 target", envTargets, os.Getenv(envTargets))
	}
	return targets
}

func isIPv6Target(target string) bool {
	host, _, err := net.SplitHostPort(target)
	return err == nil && strings.Contains(host, ":")
}

// installedRule returns the only rule in the launcher's chain after checking
// every expression, and its packet counter.
func installedRule(t *testing.T, conn *nftables.Conn, uid uint32) uint64 {
	t.Helper()
	table, err := conn.ListTableOfFamily(tableName, nftables.TableFamilyINet)
	if err != nil {
		t.Fatal(err)
	}
	chain, err := conn.ListChain(table, chainName)
	if err != nil {
		t.Fatal(err)
	}
	if chain.Type != nftables.ChainTypeFilter || *chain.Hooknum != *nftables.ChainHookOutput || *chain.Priority != *nftables.ChainPriorityFilter {
		t.Fatalf("chain %s = %+v, want an output filter hook", chainName, chain)
	}
	if chain.Policy != nil && *chain.Policy != nftables.ChainPolicyAccept {
		t.Fatalf("chain %s policy = %v, want accept", chainName, *chain.Policy)
	}
	rules, err := conn.GetRules(table, chain)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 1 {
		t.Fatalf("UID %d: got %d rules, want exactly one", uid, len(rules))
	}
	got := rules[0].Exprs
	var packets uint64
	for _, e := range got {
		if counter, ok := e.(*expr.Counter); ok {
			packets = counter.Packets
			counter.Packets, counter.Bytes = 0, 0
		}
	}
	if want := actionRule(uid); !reflect.DeepEqual(got, want) {
		t.Fatalf("kernel rule for UID %d:\n got %s\nwant %s", uid, describeExprs(got), describeExprs(want))
	}
	return packets
}

func describeExprs(exprs []expr.Any) string {
	parts := make([]string, len(exprs))
	for i, e := range exprs {
		parts[i] = fmt.Sprintf("%T%+v", e, e)
	}
	return strings.Join(parts, " ")
}

func TestKernelRuleReplacement(t *testing.T) {
	requireKernelTest(t)
	conn := &nftables.Conn{}
	foreign := conn.AddTable(&nftables.Table{Name: "runner_network_foreign_test", Family: nftables.TableFamilyINet})
	if err := conn.Flush(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.DelTable(foreign)
		if err := conn.Flush(); err != nil {
			t.Error(err)
		}
	})
	for _, uid := range []uint32{65534, 65534, 65533} {
		if err := installRules(uid); err != nil {
			t.Fatal(err)
		}
		installedRule(t, conn, uid)
		if _, err := conn.ListTableOfFamily(foreign.Name, foreign.Family); err != nil {
			t.Fatalf("unrelated table changed: %v", err)
		}
	}
}

// TestKernelLauncherPrivileges launches a daemon and an action through the
// real kernel. The daemon reaches the echo servers; the action is refused at
// once and still reaches loopback.
func TestKernelLauncherPrivileges(t *testing.T) {
	requireKernelTest(t)
	kernelTargets(t)
	for _, mode := range []string{modeLaunch, modeLaunchSecurebits, modeDenyNetAdmin, modeDenySetpcap, modeDenyLockedSecurebits} {
		t.Run(mode, func(t *testing.T) {
			cmd := helperCommand(t, mode)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("helper failed: %v\n%s", err, output)
			}
			if mode != modeLaunch && mode != modeLaunchSecurebits {
				return
			}
			if want := fmt.Sprintf("bb_runner_network: rejecting non-loopback egress from UID %d", actionUID); !bytes.Contains(output, []byte(want)) {
				t.Errorf("launcher output lacks %q:\n%s", want, output)
			}
			// Each launch replaces the table, so the counter only holds this
			// mode's packets: the action's refused traffic must have hit it.
			if packets := installedRule(t, &nftables.Conn{}, actionUID); packets == 0 {
				t.Error("reject rule counted no packets; the action's refused traffic did not reach it")
			}
		})
	}
}

// TestKernelEchoServer is the remote end of the packet checks. The kernel test
// script runs it in a second container, outside the launcher's namespace.
func TestKernelEchoServer(t *testing.T) {
	address := os.Getenv(envEchoServer)
	if address == "" {
		t.Skip("echo server for hack/test-runner-network-kernel.sh")
	}
	ctx, stop := signal.NotifyContext(context.Background(), unix.SIGTERM, unix.SIGINT)
	defer stop()
	for _, network := range []string{"tcp", "udp"} {
		if _, err := startEcho(t, network, address); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("Serving TCP and UDP echo on %s", address)
	<-ctx.Done()
}

// startEcho serves TCP or UDP echo until the test ends and returns the address.
func startEcho(t *testing.T, network, address string) (string, error) {
	t.Helper()
	if strings.HasPrefix(network, "tcp") {
		listener, err := net.Listen(network, address)
		if err != nil {
			return "", err
		}
		t.Cleanup(func() { _ = listener.Close() })
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				go func() {
					defer func() { _ = conn.Close() }()
					_, _ = io.Copy(conn, conn)
				}()
			}
		}()
		return listener.Addr().String(), nil
	}
	packets, err := net.ListenPacket(network, address)
	if err != nil {
		return "", err
	}
	t.Cleanup(func() { _ = packets.Close() })
	go func() {
		buffer := make([]byte, 1500)
		for {
			n, from, err := packets.ReadFrom(buffer)
			if err != nil {
				return
			}
			_, _ = packets.WriteTo(buffer[:n], from)
		}
	}()
	return packets.LocalAddr().String(), nil
}

// echo sends a message and waits for it to come back.
func echo(network, address string, timeout time.Duration) error {
	conn, err := net.DialTimeout(network, address, timeout)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	want := []byte("bb_runner_network echo")
	if _, err := conn.Write(want); err != nil {
		return err
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(conn, got); err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("echo returned %q", got)
	}
	return nil
}

func expectReachable(t *testing.T, network, address string) {
	t.Helper()
	var err error
	// UDP may lose a datagram while neighbor discovery completes.
	for range 3 {
		if err = echo(network, address, reachableTimeout); err == nil {
			return
		}
	}
	t.Fatalf("%s %s unreachable: %v", network, address, err)
}

// expectRefused requires the kernel to refuse traffic with the error the
// reject rule produces: EPERM for a dropped datagram, or the ICMP
// administratively-prohibited error for a TCP connect (EHOSTUNREACH for IPv4,
// EACCES for IPv6).
func expectRefused(t *testing.T, network, address string) {
	t.Helper()
	err := echo(network, address, blockedTimeout)
	switch {
	case err == nil:
		t.Fatalf("action reached %s %s", network, address)
	case !errors.Is(err, unix.EPERM) && !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EHOSTUNREACH):
		t.Fatalf("action %s %s: %v; want EPERM, EACCES or EHOSTUNREACH from the reject rule", network, address, err)
	}
}

// errPingUnavailable means net.ipv4.ping_group_range excludes the caller's
// group, so it cannot send ICMP echo without CAP_NET_RAW.
var errPingUnavailable = errors.New("unprivileged ping sockets unavailable")

// ping sends one ICMP echo request through an unprivileged ping socket and
// waits for the reply. Sending is not proof of delivery: the kernel does not
// report a netfilter drop for an ICMPv6 ping socket, so only a reply counts.
func ping(target string, timeout time.Duration) error {
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	family, protocol, request, reply := unix.AF_INET, unix.IPPROTO_ICMP, byte(8), byte(0)
	var address unix.Sockaddr
	if ip4 := ip.To4(); ip4 != nil {
		address = &unix.SockaddrInet4{Addr: [4]byte(ip4)}
	} else {
		family, protocol, request, reply = unix.AF_INET6, unix.IPPROTO_ICMPV6, 128, 129
		address = &unix.SockaddrInet6{Addr: [16]byte(ip.To16())}
	}
	fd, err := unix.Socket(family, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, protocol)
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPROTONOSUPPORT) {
		return fmt.Errorf("%w: %w", errPingUnavailable, err)
	}
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	deadline := unix.NsecToTimeval(timeout.Nanoseconds())
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &deadline); err != nil {
		return err
	}
	if err := unix.Connect(fd, address); err != nil {
		return fmt.Errorf("connect ping socket to %s: %w", ip, err)
	}
	if err := unix.Send(fd, []byte{request, 0, 0, 0, 0, 0, 0, 1}, 0); err != nil {
		return fmt.Errorf("send ICMP echo to %s: %w", ip, err)
	}
	buffer := make([]byte, 1500)
	for {
		n, err := unix.Read(fd, buffer)
		if err != nil {
			return fmt.Errorf("receive ICMP echo reply from %s: %w", ip, err)
		}
		if n > 0 && buffer[0] == reply {
			return nil
		}
	}
}

func expectPingReachable(t *testing.T, target string) {
	t.Helper()
	var err error
	for range 3 {
		if err = ping(target, reachableTimeout); err == nil {
			return
		}
	}
	if errors.Is(err, errPingUnavailable) {
		t.Fatalf("%v; set net.ipv4.ping_group_range to include GID 0, as hack/test-runner-network-kernel.sh does", err)
	}
	t.Fatalf("ping %s: %v", target, err)
}

// expectPingRefused requires that no echo reply comes back. A missing reply
// (EAGAIN) is accepted for ICMP alone, because the daemon's successful ping
// to the same target shows the reply would otherwise arrive.
func expectPingRefused(t *testing.T, target string) {
	t.Helper()
	err := ping(target, blockedTimeout)
	switch {
	case err == nil:
		t.Fatalf("action received an ICMP echo reply from %s", target)
	case errors.Is(err, errPingUnavailable):
		t.Fatalf("%v; the daemon could ping with the same group", err)
	case !errors.Is(err, unix.EPERM) && !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EHOSTUNREACH) && !errors.Is(err, unix.EAGAIN):
		t.Fatalf("action ping %s: %v; want the reject rule's error or no reply", target, err)
	}
}

func helperCommand(t *testing.T, mode string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestLaunchHelper$")
	cmd.Env = append(os.Environ(), "RUNNER_NETWORK_HELPER="+mode)
	return cmd
}

func TestLaunchHelper(t *testing.T) {
	mode := os.Getenv("RUNNER_NETWORK_HELPER")
	if mode == "" {
		t.Skip("subprocess helper")
	}
	switch mode {
	case modeLaunch, modeLaunchSecurebits:
		if mode == modeLaunchSecurebits {
			// linux/securebits.h: NOROOT, NO_SETUID_FIXUP, and KEEP_CAPS.
			runtime.LockOSThread()
			if err := unix.Prctl(unix.PR_SET_SECUREBITS, 1<<0|1<<2|1<<4, 0, 0, 0); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("RUNNER_NETWORK_HELPER", "daemon")
		t.Setenv("RUNNER_NETWORK_EXPECTED_PID", strconv.Itoa(os.Getpid()))
		launchHelper(t)
	case "daemon":
		verifyDaemon(t)
	case "action":
		verifyAction(t)
	case "sleep":
		time.Sleep(3 * time.Second)
	case modeDenyNetAdmin, modeDenySetpcap, modeDenyLockedSecurebits:
		denyLaunch(t, mode)
	default:
		t.Fatalf("unexpected daemon execution in mode %q", mode)
	}
}

func denyLaunch(t *testing.T, mode string) {
	t.Helper()
	runtime.LockOSThread()
	if mode == modeDenyLockedSecurebits {
		// linux/securebits.h: NOROOT and NOROOT_LOCKED cannot be cleared.
		if err := unix.Prctl(unix.PR_SET_SECUREBITS, 1<<0|1<<1, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
	} else {
		capability := unix.CAP_NET_ADMIN
		if mode == modeDenySetpcap {
			capability = unix.CAP_SETPCAP
		}
		var caps [2]unix.CapUserData
		header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
		if err := unix.Capget(&header, &caps[0]); err != nil {
			t.Fatal(err)
		}
		caps[0].Effective &^= 1 << capability
		caps[0].Permitted &^= 1 << capability
		if err := unix.Capset(&header, &caps[0]); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("RUNNER_NETWORK_HELPER", "unexpected-daemon")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := Launch(Config{UID: 65534, Command: []string{executable, "-test.run=^TestLaunchHelper$"}}); err == nil {
		t.Fatal("launcher accepted incompatible setup privileges")
	}
}

func launchHelper(t *testing.T) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := Launch(Config{UID: 65534, Command: []string{executable, "-test.run=^TestLaunchHelper$"}}); err != nil {
		t.Fatal(err)
	}
}

func verifyDaemon(t *testing.T) {
	t.Helper()
	if os.Getenv("RUNNER_NETWORK_EXPECTED_PID") != strconv.Itoa(os.Getpid()) {
		t.Fatal("launcher did not preserve the PID")
	}
	var caps [2]unix.CapUserData
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	if err := unix.Capget(&header, &caps[0]); err != nil {
		t.Fatal(err)
	}
	want := [2]unix.CapUserData{{Effective: daemonCapabilities, Permitted: daemonCapabilities}, {}}
	if caps != want || os.Getuid() != 0 {
		t.Fatalf("daemon credentials: uid %d, capabilities %+v", os.Getuid(), caps)
	}
	if err := verifyPrctlState(unix.CAP_LAST_CAP); err != nil {
		t.Fatal(err)
	}
	// Only the action UID is filtered: the daemon's own sockets reach every
	// target, which also shows the targets answer.
	for _, target := range kernelTargets(t) {
		expectReachable(t, "tcp", target)
		expectReachable(t, "udp", target)
		expectPingReachable(t, target)
	}
	cmd := helperCommand(t, "action")
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 0}}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("action did not drop credentials: %v\n%s", err, output)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	cmd = exec.CommandContext(ctx, cmd.Path, "-test.run=^TestLaunchHelper$")
	cmd.Env = append(os.Environ(), "RUNNER_NETWORK_HELPER=sleep")
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 0}}
	started := time.Now()
	err := cmd.Run()
	if err == nil || ctx.Err() == nil || time.Since(started) > 2*time.Second {
		t.Fatalf("cross-UID cancellation failed: %v (elapsed %s)", err, time.Since(started))
	}
}

func verifyAction(t *testing.T) {
	t.Helper()
	var caps [2]unix.CapUserData
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	if err := unix.Capget(&header, &caps[0]); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 65534 || caps != [2]unix.CapUserData{} {
		t.Fatalf("action credentials: uid %d, capabilities %+v", os.Getuid(), caps)
	}
	nnp, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	if err != nil || nnp != 1 {
		t.Fatal(fmt.Errorf("action no-new-privileges: %d, %v", nnp, err))
	}
	if err := unix.Setuid(0); err == nil {
		t.Fatal("action regained root")
	}
	for _, target := range kernelTargets(t) {
		expectRefused(t, "tcp", target)
		expectRefused(t, "udp", target)
		expectPingRefused(t, target)
	}
	// Loopback stays open, including to listeners the action owns.
	loopback := []string{"127.0.0.1:0"}
	if os.Getenv(envRequireIPv6) == "1" {
		loopback = append(loopback, "[::1]:0")
	}
	for _, address := range loopback {
		for _, network := range []string{"tcp", "udp"} {
			listening, err := startEcho(t, network, address)
			if err != nil {
				t.Fatal(err)
			}
			expectReachable(t, network, listening)
		}
	}
}
