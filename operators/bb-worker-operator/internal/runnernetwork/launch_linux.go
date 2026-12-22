//go:build linux

package runnernetwork

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/google/nftables"
	"github.com/google/nftables/expr"
	"golang.org/x/sys/unix"
)

const (
	tableName = "bb_runner_network"
	chainName = "action_output"
	// Credential switching and cross-UID timeout/cancellation are the daemon's
	// only privileges. In particular, neither daemon nor actions can edit rules.
	daemonCapabilities = uint32(1<<unix.CAP_KILL | 1<<unix.CAP_SETUID | 1<<unix.CAP_SETGID)
)

// Launch installs an atomic IPv4/IPv6 rule, drops setup privileges, and replaces
// this process with the runner. On error it never starts the runner. The caller
// must exit after an error: the calling OS thread deliberately remains locked,
// since Linux capabilities, securebits, and no-new-privileges are per-thread.
func Launch(config Config) error {
	if err := config.Validate(); err != nil {
		return err
	}
	if os.Getuid() != 0 || os.Geteuid() != 0 {
		return errors.New("runner network setup requires UID 0")
	}
	runtime.LockOSThread()
	if err := installRules(config.UID); err != nil {
		return fmt.Errorf("install action network isolation: %w", err)
	}
	if err := dropCapabilities(); err != nil {
		return fmt.Errorf("drop runner setup privileges: %w", err)
	}
	// The rule and capabilities are verified; say so before the runner's own
	// logs start, so a pod's log shows which policy its actions run under.
	_, _ = fmt.Fprintf(os.Stderr, "bb_runner_network: rejecting non-loopback egress from UID %d; starting %s\n", config.UID, config.Command[0])
	// exec preserves the container's PID and signal handling. All other Go
	// runtime threads disappear; only this verified thread's credentials survive.
	if err := unix.Exec(config.Command[0], config.Command, os.Environ()); err != nil {
		return fmt.Errorf("exec runner: %w", err)
	}
	return errors.New("exec runner unexpectedly returned")
}

func installRules(uid uint32) error {
	conn := &nftables.Conn{}
	table := &nftables.Table{Name: tableName, Family: nftables.TableFamilyINet}
	// Ensure the table exists, then replace it in the SAME kernel transaction.
	// This also clears obsolete chains/rules after a container restart, without
	// touching other tables or leaving a window where the old policy is absent.
	conn.AddTable(table)
	conn.DelTable(table)
	conn.AddTable(table)
	chain := conn.AddChain(&nftables.Chain{
		Name: chainName, Table: table, Type: nftables.ChainTypeFilter,
		Hooknum: nftables.ChainHookOutput, Priority: nftables.ChainPriorityFilter,
	})
	conn.AddRule(&nftables.Rule{Table: table, Chain: chain, Exprs: actionRule(uid)})
	return conn.Flush()
}

// actionRule rejects every packet from a socket the action UID owns unless it
// leaves through the loopback interface. The rule matches the socket owner, so
// it covers TCP, UDP, ICMP ping sockets and any other protocol alike.
func actionRule(uid uint32) []expr.Any {
	loopback := make([]byte, 16) // Linux IFNAMSIZ; compare the entire name.
	copy(loopback, "lo")
	return []expr.Any{
		&expr.Meta{Key: expr.MetaKeySKUID, Register: 1},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: binary.NativeEndian.AppendUint32(nil, uid)},
		&expr.Meta{Key: expr.MetaKeyOIFNAME, Register: 1},
		&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: loopback},
		&expr.Counter{},
		&expr.Reject{Type: unix.NFT_REJECT_ICMPX_UNREACH, Code: unix.NFT_REJECT_ICMPX_ADMIN_PROHIBITED},
	}
}

func dropCapabilities() error {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("set no-new-privileges: %w", err)
	}
	// Use normal root exec and setuid capability semantics. Inherited NOROOT
	// would remove the daemon's required capabilities on exec; NO_SETUID_FIXUP
	// would preserve capabilities across an action's UID switch. Locked flags
	// that prevent normalization fail closed while SETPCAP is still available.
	if err := unix.Prctl(unix.PR_SET_SECUREBITS, 0, 0, 0, 0); err != nil {
		return fmt.Errorf("clear securebits: %w", err)
	}
	if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
		return fmt.Errorf("clear ambient capabilities: %w", err)
	}
	last, err := pruneBoundingSet()
	if err != nil {
		return err
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	want := [2]unix.CapUserData{{Effective: daemonCapabilities, Permitted: daemonCapabilities}, {}}
	if err := unix.Capset(&header, &want[0]); err != nil {
		return fmt.Errorf("set daemon capabilities: %w", err)
	}
	var got [2]unix.CapUserData
	if err := unix.Capget(&header, &got[0]); err != nil {
		return fmt.Errorf("verify daemon capabilities: %w", err)
	}
	if got != want {
		return fmt.Errorf("daemon capability verification failed: got %+v", got)
	}
	return verifyPrctlState(last)
}

func retainedCapability(capability int) bool {
	return capability == unix.CAP_KILL || capability == unix.CAP_SETUID || capability == unix.CAP_SETGID
}

func pruneBoundingSet() (int, error) {
	// Query the kernel, rather than CAP_LAST_CAP from the build headers: a
	// newer kernel may know additional capabilities that must also be removed.
	for capability := range 1024 {
		present, err := unix.PrctlRetInt(unix.PR_CAPBSET_READ, uintptr(capability), 0, 0, 0)
		if errors.Is(err, unix.EINVAL) {
			return capability - 1, nil
		}
		if err != nil {
			return 0, fmt.Errorf("read bounding capability %d: %w", capability, err)
		}
		if retainedCapability(capability) {
			if present != 1 {
				return 0, fmt.Errorf("required daemon capability %d is absent", capability)
			}
			continue
		}
		if err := unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(capability), 0, 0, 0); err != nil {
			return 0, fmt.Errorf("drop bounding capability %d: %w", capability, err)
		}
	}
	return 0, errors.New("kernel capability range exceeds supported limit")
}

func verifyPrctlState(last int) error {
	securebits, err := unix.PrctlRetInt(unix.PR_GET_SECUREBITS, 0, 0, 0, 0)
	if err != nil || securebits != 0 {
		return fmt.Errorf("verify securebits: value %d, error %v", securebits, err)
	}
	nnp, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	if err != nil || nnp != 1 {
		return fmt.Errorf("verify no-new-privileges: value %d, error %v", nnp, err)
	}
	for capability := 0; capability <= last; capability++ {
		bound, err := unix.PrctlRetInt(unix.PR_CAPBSET_READ, uintptr(capability), 0, 0, 0)
		if err != nil || (bound == 1) != retainedCapability(capability) {
			return fmt.Errorf("verify bounding capability %d: value %d, error %v", capability, bound, err)
		}
		ambient, err := unix.PrctlRetInt(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_IS_SET, uintptr(capability), 0, 0)
		if err != nil || ambient != 0 {
			return fmt.Errorf("verify ambient capability %d: value %d, error %v", capability, ambient, err)
		}
	}
	return nil
}
