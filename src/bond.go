package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type bondRename struct {
	from string
	to   string
	mac  string
}

type bondSettings struct {
	name    string
	slaves  []string
	mode    string
	mac     string
	dhcp    bool
	ip      string
	netmask string
	gateway string
	dns1    string
	dns2    string
	ipv6    bool
	v6addr  string
	v6gw    string

	renameFrom string
	renameTo   string
	renameMAC  string
	renames    []bondRename
}

var bondMACRe = regexp.MustCompile(`^[0-9a-fA-F]{2}(:[0-9a-fA-F]{2}){5}$`)
var bondUdevBackup string
var bondNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func bondNameOK(s string) bool {
	return s != "" && len(s) <= 15 && bondNameRe.MatchString(s)
}

func bondMACOK(s string) bool {
	return s == "" || bondMACRe.MatchString(s)
}

func bondIfaceExists(name string) bool {
	_, err := os.Stat("/sys/class/net/" + name)
	return err == nil
}

func bondIsMaster(name string) bool {
	_, err := os.Stat("/sys/class/net/" + name + "/bonding")
	return err == nil
}

func bondFreeRename(base string) string {
	base = base + "old"
	if len(base) > 15 {
		base = base[:15]
	}
	cand := base
	for i := 1; bondIfaceExists(cand); i++ {
		suffix := strconv.Itoa(i)
		if len(base)+len(suffix) > 15 {
			cand = base[:15-len(suffix)] + suffix
		} else {
			cand = base + suffix
		}
	}
	return cand
}

func bondLinkFile(to string) string {
	return "/etc/systemd/network/10-linux-tty-" + to + ".link"
}

func bondUpdateUdevRules(mac, oldName, newName string) bool {
	if mac == "" {
		return false
	}
	dirs := []string{"/etc/udev/rules.d", "/run/udev/rules.d"}
	re := regexp.MustCompile(`(?i)(NAME\s*:?=\s*)"` + regexp.QuoteMeta(oldName) + `"`)
	changed := false
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			data, err := os.ReadFile(path)
			if err != nil || !strings.Contains(strings.ToLower(string(data)), strings.ToLower(mac)) {
				continue
			}
			lines := strings.Split(string(data), "\n")
			fileChanged := false
			for i, line := range lines {
				if !strings.Contains(strings.ToLower(line), strings.ToLower(mac)) {
					continue
				}
				nl := re.ReplaceAllString(line, `${1}"`+newName+`"`)
				if nl != line {
					lines[i] = nl
					fileChanged = true
				}
			}
			if !fileChanged {
				continue
			}
			if bondUdevBackup == "" {
				os.MkdirAll(bakDir, 0700)
				bondUdevBackup = filepath.Join(bakDir, "udev."+time.Now().Format("20060102_150405"))
				os.MkdirAll(bondUdevBackup, 0700)
			}
			os.WriteFile(filepath.Join(bondUdevBackup, e.Name()), data, 0600)
			writeFileAtomic(path, strings.Join(lines, "\n"), 0644)
			changed = true
		}
	}
	return changed
}

func bondWriteRenameRule(mac, oldName, newName string) {
	if mac == "" {
		mac = readFileTrim("/sys/class/net/" + oldName + "/address")
	}
	changed := bondUpdateUdevRules(mac, oldName, newName)
	os.MkdirAll("/etc/systemd/network", 0755)
	content := "[Match]\nMACAddress=" + mac + "\n\n[Link]\nName=" + newName + "\n"
	writeFileAtomic(bondLinkFile(newName), content, 0644)
	if changed || mac == "" {
		return
	}
	// No existing rule was rewritten; add our own rule.
	rulePath := "/etc/udev/rules.d/70-linux-tty-bond-rename.rules"
	line := "SUBSYSTEM==\"net\", ACTION==\"add\", ATTR{address}==\"" + strings.ToLower(mac) + "\", NAME=\"" + newName + "\"\n"
	old, _ := os.ReadFile(rulePath)
	var kept []string
	macMatch := `ATTR{address}=="` + strings.ToLower(mac) + `"`
	for _, l := range strings.Split(string(old), "\n") {
		if strings.Contains(l, macMatch) {
			continue
		}
		if strings.TrimSpace(l) != "" {
			kept = append(kept, l)
		}
	}
	kept = append(kept, strings.TrimSpace(line))
	writeFileAtomic(rulePath, strings.Join(kept, "\n")+"\n", 0644)
}

func bondUpdateUdevRulesForMac(mac, newName string) bool {
	if mac == "" {
		return false
	}
	re := regexp.MustCompile(`(?i)(NAME\s*:?=\s*)"([^"]+)"`)
	changed := false
	for _, dir := range []string{"/etc/udev/rules.d"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			data, err := os.ReadFile(path)
			if err != nil || !strings.Contains(strings.ToLower(string(data)), strings.ToLower(mac)) {
				continue
			}
			lines := strings.Split(string(data), "\n")
			fileChanged := false
			for i, line := range lines {
				if !strings.Contains(strings.ToLower(line), strings.ToLower(mac)) {
					continue
				}
				m := re.FindStringSubmatch(line)
				if len(m) < 3 || m[2] == newName {
					continue
				}
				lines[i] = re.ReplaceAllString(line, `${1}"`+newName+`"`)
				fileChanged = true
			}
			if !fileChanged {
				continue
			}
			if bondUdevBackup == "" {
				os.MkdirAll(bakDir, 0700)
				bondUdevBackup = filepath.Join(bakDir, "udev."+time.Now().Format("20060102_150405"))
				os.MkdirAll(bondUdevBackup, 0700)
			}
			os.WriteFile(filepath.Join(bondUdevBackup, e.Name()), data, 0600)
			writeFileAtomic(path, strings.Join(lines, "\n"), 0644)
			changed = true
		}
	}
	return changed
}

func bondCleanStaleLinks(mac, keepName string) {
	if mac == "" {
		return
	}
	files, _ := filepath.Glob("/etc/systemd/network/*.link")
	for _, path := range files {
		if filepath.Base(path) == filepath.Base(bondLinkFile(keepName)) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		linkMAC, linkName := "", ""
		for _, line := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "MACAddress=") {
				linkMAC = strings.TrimSpace(strings.TrimPrefix(t, "MACAddress="))
			}
			if strings.HasPrefix(t, "Name=") {
				linkName = strings.TrimSpace(strings.TrimPrefix(t, "Name="))
			}
		}
		if !strings.EqualFold(linkMAC, mac) || linkName == keepName {
			continue
		}
		os.MkdirAll(bakDir, 0700)
		backup := filepath.Join(bakDir, "links."+time.Now().Format("20060102_150405"))
		os.MkdirAll(backup, 0700)
		os.WriteFile(filepath.Join(backup, filepath.Base(path)), data, 0600)
		os.Remove(path)
	}
}

func bondRepairRenameRules() {
	files, _ := filepath.Glob("/etc/systemd/network/10-linux-tty-*.link")
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		mac, name := "", ""
		for _, line := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "MACAddress=") {
				mac = strings.TrimSpace(strings.TrimPrefix(t, "MACAddress="))
			}
			if strings.HasPrefix(t, "Name=") {
				name = strings.TrimSpace(strings.TrimPrefix(t, "Name="))
			}
		}
		if mac != "" && name != "" {
			bondCleanStaleLinks(mac, name)
			bondUpdateUdevRulesForMac(mac, name)
		}
	}
}

func bondRemoveRenameRule(to string) {
	os.Remove(bondLinkFile(to))
	if bondUdevBackup != "" {
		entries, _ := os.ReadDir(bondUdevBackup)
		for _, e := range entries {
			b, err := os.ReadFile(filepath.Join(bondUdevBackup, e.Name()))
			if err == nil {
				// Restore to /etc/udev/rules.d; /run is ephemeral and will be
				// regenerated, so only persistent rules need restoration.
				os.WriteFile(filepath.Join("/etc/udev/rules.d", e.Name()), b, 0644)
			}
		}
		os.RemoveAll(bondUdevBackup)
		bondUdevBackup = ""
	}
	rulePath := "/etc/udev/rules.d/70-linux-tty-bond-rename.rules"
	data, err := os.ReadFile(rulePath)
	if err != nil {
		return
	}
	var kept []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, `NAME="`+to+`"`) {
			continue
		}
		if strings.TrimSpace(line) != "" {
			kept = append(kept, line)
		}
	}
	if len(kept) == 0 {
		os.Remove(rulePath)
		return
	}
	writeFileAtomic(rulePath, strings.Join(kept, "\n")+"\n", 0644)
}

func bondDetachFromMaster(name, target string) {
	link, err := os.Readlink("/sys/class/net/" + name + "/master")
	if err != nil {
		return
	}
	master := filepath.Base(link)
	run("ip", "link", "set", "dev", name, "nomaster")
	if master != "" && master != target && bondIsMaster(master) {
		run("ip", "link", "set", master, "down")
		run("ip", "link", "del", master)
		switch netBackend {
		case "rhel":
			os.Remove(filepath.Join(ifcfgDir, "ifcfg-"+master))
		case "debian":
			debianRewriteBlock(master, "# replaced by "+target)
		}
	}
}

func bondRenameMembers(c bondSettings) bool {
	for _, r := range c.renames {
		tmp := c
		tmp.renameFrom = r.from
		tmp.renameTo = r.to
		tmp.renameMAC = r.mac
		if !bondRenameExisting(tmp) {
			return false
		}
	}
	return true
}

func bondRenameExisting(c bondSettings) bool {
	if c.renameFrom == "" || c.renameTo == "" {
		return true
	}
	bondDetachFromMaster(c.renameFrom, c.name)
	os.Remove(bondLinkFile(c.renameFrom))
	mac := readFileTrim("/sys/class/net/" + c.renameFrom + "/address")
	if mac == "" {
		mac = c.renameMAC
	}
	bondCleanStaleLinks(mac, c.renameTo)
	bondWriteRenameRule(mac, c.renameFrom, c.renameTo)
	run("ip", "link", "set", "dev", c.renameFrom, "down")
	if out, err := run("ip", "link", "set", "dev", c.renameFrom, "name", c.renameTo); err != nil {
		fmt.Printf("ERROR: rename %s -> %s failed: %s\n", c.renameFrom, c.renameTo, out)
		return false
	}
	if !bondIfaceExists(c.renameTo) {
		fmt.Printf("ERROR: renamed interface %s not found.\n", c.renameTo)
		return false
	}
	// Persist the rename in the native config before the bond writer replaces
	// the slave stanza.
	switch netBackend {
	case "rhel":
		oldPath := filepath.Join(ifcfgDir, "ifcfg-"+c.renameFrom)
		if b, err := os.ReadFile(oldPath); err == nil {
			text := string(b)
			reDev := regexp.MustCompile(`(?m)^DEVICE=.*$`)
			reName := regexp.MustCompile(`(?m)^NAME=.*$`)
			text = reDev.ReplaceAllString(text, "DEVICE="+c.renameTo)
			text = reName.ReplaceAllString(text, "NAME="+c.renameTo)
			writeFileAtomic(filepath.Join(ifcfgDir, "ifcfg-"+c.renameTo), text, 0644)
			os.Remove(oldPath)
		}
	case "debian":
		// Remove the old iface/auto stanza; bondWriteDebian will create the
		// renamed slave stanza explicitly.
		debianRewriteBlock(c.renameFrom, "# renamed to "+c.renameTo)
	}
	return true
}

func bondCandidates() []string {
	entries, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if n == "lo" || strings.HasPrefix(n, "veth") || strings.HasPrefix(n, "docker") ||
			strings.HasPrefix(n, "virbr") || strings.HasPrefix(n, "tun") || strings.HasPrefix(n, "tap") ||
			strings.HasPrefix(n, "br-") || strings.HasPrefix(n, "vnet") {
			continue
		}
		if _, err := os.Stat("/sys/class/net/" + n + "/device"); err != nil {
			continue
		}
		if bondIsMaster(n) {
			continue
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func bondPrompt(prompt, def string) (string, bool) {
	if def != "" {
		prompt = fmt.Sprintf("%s [%s]: ", prompt, def)
	} else if !strings.HasSuffix(prompt, ": ") {
		prompt += ": "
	}
	v, intr := ask(prompt)
	if intr {
		return "", true
	}
	v = strings.TrimSpace(v)
	if v == "" {
		v = def
	}
	return v, false
}

func bondConfirm(prompt string) bool {
	v, intr := ask(prompt + " [y/N]: ")
	if intr {
		return false
	}
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "y" || v == "yes"
}

func bondReadIPv4(def string) (string, string, bool) {
	for i := 0; i < maxTries; i++ {
		v, intr := bondPrompt("Bond IPv4 address (CIDR or IP; prefix optional)", def)
		if intr {
			return "", "", false
		}
		if v == "" {
			continue
		}
		if !strings.Contains(v, "/") {
			v += "/24"
		}
		ip, ipnet, err := net.ParseCIDR(v)
		if err != nil || ip.To4() == nil {
			fmt.Println("ERROR: invalid IPv4 address/prefix.")
			continue
		}
		ones, _ := ipnet.Mask.Size()
		return ip.String(), prefixToMask(ones), true
	}
	return "", "", false
}

func bondReadGateway(ip, mask, def string) string {
	suggest := def
	if suggest == "" {
		suggest = suggestGateway(net.ParseIP(ip).To4(), net.IPMask(net.ParseIP(mask).To4()))
	}
	for i := 0; i < maxTries; i++ {
		v, intr := bondPrompt("Gateway (blank/'none' = no default route)", suggest)
		if intr {
			return ""
		}
		v = strings.TrimSpace(v)
		if v == "" || v == "none" || v == "-" {
			return ""
		}
		if !isValidIPv4(v) {
			fmt.Println("ERROR: invalid IPv4 gateway.")
			continue
		}
		if v == ip {
			fmt.Println("ERROR: gateway cannot equal the bond IP.")
			continue
		}
		return v
	}
	return ""
}

func bondReadDNS() (string, string) {
	d := readResolvConfDNS()
	d1, d2 := "223.6.6.6", "223.5.5.5"
	if len(d) > 0 && usableNameserver(d[0]) {
		d1 = d[0]
	}
	if len(d) > 1 && usableNameserver(d[1]) {
		d2 = d[1]
	}
	v, intr := bondPrompt("DNS1", d1)
	if intr {
		return "", ""
	}
	w, _ := bondPrompt("DNS2", d2)
	if !usableNameserver(v) {
		v = d1
	}
	if !usableNameserver(w) {
		w = d2
	}
	return v, w
}

func bondReadIPv6() (bool, string, string, bool) {
	if !bondConfirm("Configure IPv6 now?") {
		return false, "", "", true
	}
	var addr string
	for i := 0; i < maxTries; i++ {
		v, intr := bondPrompt("IPv6 address (CIDR, e.g. 2409:8c74::16/64)", "")
		if intr {
			return false, "", "", false
		}
		if v == "" {
			continue
		}
		if !strings.Contains(v, "/") {
			v += "/64"
		}
		ip, _, err := net.ParseCIDR(v)
		if err != nil || ip.To4() != nil {
			fmt.Println("ERROR: invalid IPv6 address/prefix.")
			continue
		}
		addr = v
		break
	}
	if addr == "" {
		return false, "", "", false
	}
	gw, intr := bondPrompt("IPv6 gateway (blank = none)", "")
	if intr {
		return false, "", "", false
	}
	if gw != "" {
		ip := net.ParseIP(gw)
		if ip == nil || ip.To4() != nil {
			fmt.Println("ERROR: invalid IPv6 gateway.")
			return false, "", "", false
		}
	}
	return true, addr, gw, true
}

func debianIPv6Block(path, name string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var out []string
	in := false
	for _, raw := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, "\r")
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) >= 3 && f[0] == "iface" && f[1] == name && f[2] == "inet6" {
			in = true
			out = append(out, line)
			continue
		}
		if in {
			if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
				out = append(out, line)
				continue
			}
			break
		}
	}
	return strings.Join(out, "\n")
}

func ensureIfenslave() bool {
	if _, err := exec.LookPath("ifenslave"); err == nil {
		return true
	}
	// Debian 12 ships ifenslave as ifupdown hooks only; there is no
	// /usr/sbin/ifenslave binary. The hook is what actually enslaves ports.
	if fileExists("/etc/network/if-pre-up.d/ifenslave") &&
		fileExists("/etc/network/if-up.d/ifenslave") {
		return true
	}
	fmt.Println("ifenslave is required for Debian bond configuration.")
	if !bondConfirm("Install ifenslave with apt-get now?") {
		fmt.Println("Cancelled: ifenslave is required.")
		return false
	}
	c := exec.Command("apt-get", "update")
	c.Stdout, c.Stderr, c.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := c.Run(); err != nil {
		fmt.Printf("ERROR: apt-get update failed: %v\n", err)
		return false
	}
	c = exec.Command("apt-get", "install", "-y", "ifenslave")
	c.Stdout, c.Stderr, c.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := c.Run(); err != nil {
		fmt.Printf("ERROR: apt-get install ifenslave failed: %v\n", err)
		return false
	}
	_, err := exec.LookPath("ifenslave")
	return err == nil
}

func bondModeOptions(mode string) string {
	// CentOS 7 initscripts/NetworkManager want the numeric kernel mode in
	// BONDING_OPTS. String names like "802.3ad" can leave the bond down.
	kernelMode := mode
	switch mode {
	case "balance-rr":
		kernelMode = "0"
	case "active-backup":
		kernelMode = "1"
	case "802.3ad":
		kernelMode = "4"
	}
	opts := "mode=" + kernelMode + " miimon=100"
	if mode == "802.3ad" {
		opts += " lacp_rate=fast xmit_hash_policy=layer3+4"
	}
	return opts
}

func bondDebianModeOpts(mode string) []string {
	out := []string{"bond-mode " + mode, "bond-miimon 100"}
	if mode == "802.3ad" {
		out = append(out, "bond-lacp-rate fast", "bond-xmit-hash-policy layer3+4")
	}
	return out
}

func bondWriteRHEL(c bondSettings, nmControlled bool) error {
	os.MkdirAll(ifcfgDir, 0755)
	nm := "no"
	if nmControlled {
		nm = "yes"
	}
	master := "TYPE=Bond\nBONDING_MASTER=yes\n"
	master += "DEVICE=" + c.name + "\nNAME=" + c.name + "\n"
	master += "ONBOOT=yes\nNM_CONTROLLED=" + nm + "\n"
	master += "IPV4_FAILURE_FATAL=no\n"
	if c.dhcp {
		master += "BOOTPROTO=dhcp\n"
	} else {
		master += "BOOTPROTO=none\n"
		master += "IPADDR=" + c.ip + "\nNETMASK=" + c.netmask + "\n"
		if c.gateway != "" {
			master += "GATEWAY=" + c.gateway + "\n"
		}
		if c.dns1 != "" {
			master += "DNS1=" + c.dns1 + "\n"
		}
		if c.dns2 != "" {
			master += "DNS2=" + c.dns2 + "\n"
		}
		master += "PEERDNS=no\n"
	}
	if c.ipv6 {
		master += "IPV6INIT=yes\nIPV6_AUTOCONF=no\nIPV6_FAILURE_FATAL=no\n"
		master += "IPV6ADDR=" + c.v6addr + "\n"
		if c.v6gw != "" {
			master += "IPV6_DEFAULTGW=" + c.v6gw + "\n"
		}
	} else if old, err := os.ReadFile(filepath.Join(ifcfgDir, "ifcfg-"+c.name)); err == nil {
		// Preserve existing IPv6 settings when the user did not reconfigure them.
		for _, line := range strings.Split(string(old), "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "IPV6") && strings.Contains(t, "=") {
				master += t + "\n"
			}
		}
	}
	if c.mac != "" {
		master += "MACADDR=" + c.mac + "\n"
	}
	master += "BONDING_OPTS=\"" + bondModeOptions(c.mode) + "\"\n"
	if err := writeFileAtomic(filepath.Join(ifcfgDir, "ifcfg-"+c.name), master, 0644); err != nil {
		return err
	}
	for _, s := range c.slaves {
		slave := "TYPE=Ethernet\nDEVICE=" + s + "\nNAME=" + s + "\n"
		slave += "BOOTPROTO=none\nONBOOT=yes\nNM_CONTROLLED=" + nm + "\n"
		slave += "MASTER=" + c.name + "\nSLAVE=yes\n"
		if err := writeFileAtomic(filepath.Join(ifcfgDir, "ifcfg-"+s), slave, 0644); err != nil {
			return err
		}
	}
	return nil
}

func bondWriteDebian(c bondSettings) error {
	for _, s := range c.slaves {
		block := "auto " + s + "\n" +
			"iface " + s + " inet manual\n" +
			"    bond-master " + c.name + "\n"
		if err := debianRewriteBlock(s, block); err != nil {
			return err
		}
	}
	var b strings.Builder
	b.WriteString("auto " + c.name + "\n")
	if c.dhcp {
		b.WriteString("iface " + c.name + " inet dhcp\n")
	} else {
		b.WriteString("iface " + c.name + " inet static\n")
		b.WriteString("    address " + c.ip + "\n")
		b.WriteString("    netmask " + c.netmask + "\n")
		if c.gateway != "" {
			b.WriteString("    gateway " + c.gateway + "\n")
		}
		if c.dns1 != "" {
			b.WriteString("    dns-nameservers " + c.dns1)
			if c.dns2 != "" {
				b.WriteString(" " + c.dns2)
			}
			b.WriteString("\n")
		}
	}
	for _, line := range bondDebianModeOpts(c.mode) {
		b.WriteString("    " + line + "\n")
	}
	b.WriteString("    bond-slaves " + strings.Join(c.slaves, " ") + "\n")
	if c.mac != "" {
		b.WriteString("    hwaddress ether " + c.mac + "\n")
	}
	if c.ipv6 {
		b.WriteString("\niface " + c.name + " inet6 static\n")
		b.WriteString("    address " + c.v6addr + "\n")
		if c.v6gw != "" {
			b.WriteString("    gateway " + c.v6gw + "\n")
		}
	} else if old := debianIPv6Block(interfacesF, c.name); old != "" {
		b.WriteString("\n" + old + "\n")
	}
	return debianRewriteBlock(c.name, b.String())
}

func bondWriteNetplan(c bondSettings) error {
	renderer := netplanRendererFor(c.name)
	if renderer == "" {
		renderer = "networkd"
	}
	var b strings.Builder
	b.WriteString("network:\n  version: 2\n  renderer: " + renderer + "\n  ethernets:\n")
	for _, s := range c.slaves {
		b.WriteString("    " + s + ":\n      dhcp4: false\n      optional: true\n")
	}
	b.WriteString("  bonds:\n    " + c.name + ":\n      interfaces: [" + strings.Join(c.slaves, ", ") + "]\n")
	if c.dhcp {
		b.WriteString("      dhcp4: true\n")
	} else {
		prefix := "24"
		if m := net.ParseIP(c.netmask).To4(); m != nil {
			prefix = strconv.Itoa(maskSize(m))
		}
		addrs := []string{c.ip + "/" + prefix}
		if c.ipv6 {
			addrs = append(addrs, c.v6addr)
		}
		b.WriteString("      dhcp4: false\n      addresses: [" + strings.Join(addrs, ", ") + "]\n")
		if c.gateway != "" || c.v6gw != "" {
			b.WriteString("      routes:\n")
			if c.gateway != "" {
				b.WriteString("        - to: default\n          via: " + c.gateway + "\n")
			}
			if c.v6gw != "" {
				b.WriteString("        - to: \"::/0\"\n          via: " + c.v6gw + "\n")
			}
		}
	}
	if c.dns1 != "" {
		b.WriteString("      nameservers:\n        addresses: [" + c.dns1)
		if c.dns2 != "" {
			b.WriteString(", " + c.dns2)
		}
		b.WriteString("]\n")
	}
	if c.mac != "" {
		b.WriteString("      macaddress: " + c.mac + "\n")
	}
	b.WriteString("      parameters:\n        mode: " + c.mode + "\n        mii-monitor-interval: 100\n")
	if c.mode == "802.3ad" {
		b.WriteString("        lacp-rate: fast\n        transmit-hash-policy: layer3+4\n")
	}
	return writeFileAtomic(netplanConfigPath, b.String(), 0600)
}

func bondLoadModule() {
	run("modprobe", "bonding")
	os.MkdirAll("/etc/modules-load.d", 0755)
	writeFileAtomic("/etc/modules-load.d/bonding.conf", "bonding\n", 0644)
	exec.Command("systemctl", "enable", "--now", "systemd-modules-load.service").Run()
}

func bondSetMAC(name, mac string) {
	if mac == "" {
		return
	}
	if out, err := run("ip", "link", "set", "dev", name, "address", mac); err != nil {
		run("ip", "link", "set", "dev", name, "down")
		run("ip", "link", "set", "dev", name, "address", mac)
		run("ip", "link", "set", "dev", name, "up")
		fmt.Printf("MAC set warning: %s\n", strings.TrimSpace(out))
	}
}

func bondPrepareSlaves(c bondSettings) {
	for _, s := range c.slaves {
		run("ip", "link", "set", "dev", s, "nomaster")
		run("ip", "link", "set", "dev", s, "down")
		run("ip", "-4", "addr", "flush", "dev", s)
		run("ip", "-6", "addr", "flush", "dev", s, "scope", "global")
	}
}

func bondRemoveStaleMasters(c bondSettings) {
	entries, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if name == c.name {
			continue
		}
		if _, err := os.Stat("/sys/class/net/" + name + "/bonding"); err != nil {
			continue
		}
		slaves := strings.Fields(readFileTrim("/sys/class/net/" + name + "/bonding/slaves"))
		allSelected := true
		for _, s := range slaves {
			found := false
			for _, want := range c.slaves {
				if s == want {
					found = true
					break
				}
			}
			if !found {
				allSelected = false
				break
			}
		}
		if len(slaves) > 0 && !allSelected {
			continue
		}
		run("ip", "link", "set", name, "down")
		run("ip", "link", "del", name)
		switch netBackend {
		case "rhel":
			os.Remove(filepath.Join(ifcfgDir, "ifcfg-"+name))
		case "debian":
			debianRewriteBlock(name, "# replaced by "+c.name)
		}
	}
}

func bondApply(c bondSettings) bool {
	bondLoadModule()
	bondPrepareSlaves(c)
	bondRemoveStaleMasters(c)
	switch netBackend {
	case "rhel":
		if isNMActive() {
			run("nmcli", "con", "reload")
			run("nmcli", "con", "up", c.name)
			for _, s := range c.slaves {
				run("nmcli", "con", "up", s)
			}
			// Some CentOS 7 NetworkManager versions import ifcfg-bond0
			// without wiring the slaves. Fall back to ifup if NM did not
			// bring the bond all the way up.
			if !bondReady(c) {
				run("ifdown", c.name)
				for _, s := range c.slaves {
					run("ifdown", s)
				}
				run("ifup", c.name)
				for _, s := range c.slaves {
					run("ifup", s)
				}
			}
		} else {
			run("ifdown", c.name)
			for _, s := range c.slaves {
				run("ifdown", s)
			}
			run("ifup", c.name)
			for _, s := range c.slaves {
				run("ifup", s)
			}
		}
	case "debian":
		// After member renames/enslaving, ifdown/ifup can leave ifupdown in
		// a half-configured state and the bond comes up with no active
		// aggregator. A full networking restart is deterministic and matches
		// the recovery procedure operators use.
		fmt.Println("Restarting Debian networking ...")
		run("systemctl", "restart", "networking")
	case "netplan":
		netplanApply()
	}
	bondSetMAC(c.name, c.mac)
	// Preconfiguration is a first-class case: the bond may be created before
	// any member cable is plugged in. Never roll back just because links are
	// down; the configuration must survive until a link comes up.
	if bondReady(c) {
		if up, total := bondSlaveLinkCounts(c.name); total > 0 && up < total {
			fmt.Printf("WARN: bond is active with %d/%d slave links up (degraded, config kept).\n", up, total)
		} else {
			fmt.Println("OK: bond link is active.")
		}
	} else {
		fmt.Println("WARN: no member link is up; bond configuration is kept and will activate when a link comes up.")
	}
	return true
}

func bondLinkReady(name string, expected int) bool {
	data, err := os.ReadFile("/proc/net/bonding/" + name)
	if err != nil {
		return false
	}
	bondUp := false
	active := false
	ports := 0
	slaveUpCount := 0
	inSlave := false
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "MII Status:") && !inSlave {
			bondUp = strings.Contains(t, "up")
			continue
		}
		if strings.HasPrefix(t, "Currently Active Slave:") {
			active = !strings.Contains(t, "None")
			continue
		}
		if strings.HasPrefix(t, "Number of ports:") {
			n := strings.TrimSpace(strings.TrimPrefix(t, "Number of ports:"))
			if v, err := strconv.Atoi(n); err == nil {
				ports = v
			}
			continue
		}
		if strings.HasPrefix(t, "Slave Interface:") {
			inSlave = true
			continue
		}
		if inSlave && strings.HasPrefix(t, "MII Status:") && strings.Contains(t, "up") {
			slaveUpCount++
		}
	}
	if !bondUp || slaveUpCount < 1 {
		return false
	}
	// A degraded bond with at least one member link up is still useful:
	// keep the configuration and warn instead of rolling back. Only zero
	// usable member links should fail.
	_ = active
	_ = ports
	return true
}

func bondSlaveLinkCounts(name string) (int, int) {
	data, err := os.ReadFile("/proc/net/bonding/" + name)
	if err != nil {
		return 0, 0
	}
	up, total := 0, 0
	inSlave := false
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "Slave Interface:") {
			inSlave = true
			total++
			continue
		}
		if inSlave && strings.HasPrefix(t, "MII Status:") && strings.Contains(t, "up") {
			up++
		}
	}
	return up, total
}
func bondReady(c bondSettings) bool {
	if !bondIfaceExists(c.name) {
		return false
	}
	if !bondLinkReady(c.name, len(c.slaves)) {
		return false
	}
	out, _ := run("ip", "-4", "-o", "addr", "show", c.name)
	if !strings.Contains(out, "inet ") {
		return false
	}
	return true
}

func bondBackup(c bondSettings) string {
	os.MkdirAll(bakDir, 0700)
	dir := filepath.Join(bakDir, "bond."+time.Now().Format("20060102_150405"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ""
	}
	switch netBackend {
	case "rhel":
		names := append([]string{c.name}, c.slaves...)
		if c.renameFrom != "" {
			names = append(names, c.renameFrom)
		}
		for _, r := range c.renames {
			names = append(names, r.from)
		}
		for _, n := range names {
			src := filepath.Join(ifcfgDir, "ifcfg-"+n)
			if b, err := os.ReadFile(src); err == nil {
				os.WriteFile(filepath.Join(dir, "ifcfg-"+n), b, 0600)
			}
		}
	case "debian":
		if b, err := os.ReadFile(interfacesF); err == nil {
			os.WriteFile(filepath.Join(dir, "interfaces"), b, 0600)
		}
	case "netplan":
		entries, _ := os.ReadDir("/etc/netplan")
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if b, err := os.ReadFile(filepath.Join("/etc/netplan", e.Name())); err == nil {
				os.WriteFile(filepath.Join(dir, e.Name()), b, 0600)
			}
		}
	}
	if b, err := os.ReadFile("/etc/modules-load.d/bonding.conf"); err == nil {
		os.WriteFile(filepath.Join(dir, "bonding.conf"), b, 0600)
	}
	return dir
}

func bondRestore(dir string, c bondSettings) {
	if dir == "" {
		return
	}
	run("ip", "link", "set", c.name, "down")
	for i := len(c.renames) - 1; i >= 0; i-- {
		r := c.renames[i]
		if bondIfaceExists(r.to) && !bondIfaceExists(r.from) {
			run("ip", "link", "set", r.to, "down")
			run("ip", "link", "set", "dev", r.to, "name", r.from)
		}
		bondRemoveRenameRule(r.to)
	}
	if c.renameFrom != "" && c.renameTo != "" {
		if bondIsMaster(c.name) {
			run("ip", "link", "del", c.name)
		}
		if bondIfaceExists(c.renameTo) && !bondIfaceExists(c.renameFrom) {
			run("ip", "link", "set", c.renameTo, "down")
			run("ip", "link", "set", "dev", c.renameTo, "name", c.renameFrom)
		}
		bondRemoveRenameRule(c.renameTo)
	}
	switch netBackend {
	case "rhel":
		entries, _ := os.ReadDir(dir)
		have := map[string]bool{}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "ifcfg-") {
				have[e.Name()] = true
			}
		}
		for _, n := range append([]string{c.name}, c.slaves...) {
			target := filepath.Join(ifcfgDir, "ifcfg-"+n)
			if !have["ifcfg-"+n] {
				os.Remove(target)
			}
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "ifcfg-") {
				b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
				os.WriteFile(filepath.Join(ifcfgDir, e.Name()), b, 0644)
			}
		}
		if isNMActive() {
			run("nmcli", "con", "reload")
		}
		run("systemctl", "restart", "network")
	case "debian":
		if b, err := os.ReadFile(filepath.Join(dir, "interfaces")); err == nil {
			os.WriteFile(interfacesF, b, 0644)
		}
		run("systemctl", "restart", "networking")
	case "netplan":
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Name() == "bonding.conf" {
				continue
			}
			b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			os.WriteFile(filepath.Join("/etc/netplan", e.Name()), b, 0600)
		}
		netplanApply()
	}
}

func bondPrintStatus(c bondSettings) {
	fmt.Println()
	fmt.Println("Bond status:")
	if out, err := run("ip", "-br", "addr", "show", c.name); err == nil && out != "" {
		fmt.Println("  " + out)
	}
	if speed := nicSpeedLabel(c.name); speed != "" {
		fmt.Println("  Speed: " + speed)
	}
	if out, err := run("cat", "/proc/net/bonding/"+c.name); err == nil {
		for _, line := range strings.Split(out, "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "Bonding Mode:") || strings.HasPrefix(t, "MII Status:") || strings.HasPrefix(t, "Speed:") {
				fmt.Println("  " + t)
			}
		}
	}
	if c.mac != "" {
		if out, err := run("ip", "link", "show", c.name); err == nil {
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, "link/ether") {
					fmt.Println("  " + strings.TrimSpace(line))
					break
				}
			}
		}
	}
}

func bondConfirmDefaultYes(prompt string) bool {
	v, intr := ask(prompt + " [Y/n]: ")
	if intr {
		return false
	}
	v = strings.ToLower(strings.TrimSpace(v))
	return v != "n" && v != "no"
}

func bondCurrentMAC(src string) string {
	return readFileTrim("/sys/class/net/" + src + "/address")
}

func bondCurrentMode(name string) string {
	out, err := run("cat", "/proc/net/bonding/"+name)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "Bonding Mode:") {
			continue
		}
		low := strings.ToLower(line)
		switch {
		case strings.Contains(low, "802.3ad"):
			return "802.3ad"
		case strings.Contains(low, "active-backup") || strings.Contains(low, "fault-tolerance"):
			return "active-backup"
		case strings.Contains(low, "round-robin") || strings.Contains(low, "load balancing"):
			return "balance-rr"
		}
	}
	return ""
}

func bondCurrentIPv4(src string) (bool, string, string, string) {
	ip, mask := "", ""
	if out, err := run("ip", "-4", "-o", "addr", "show", "dev", src); err == nil {
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			for _, x := range f {
				if !strings.Contains(x, "/") {
					continue
				}
				addr, pfx, ok := strings.Cut(x, "/")
				if !ok || !isValidIPv4(addr) {
					continue
				}
				p, err := strconv.Atoi(pfx)
				if err == nil && p >= 1 && p <= 32 {
					ip, mask = addr, prefixToMask(p)
				}
				break
			}
			if ip != "" {
				break
			}
		}
	}
	dhcp := ip == ""
	switch netBackend {
	case "rhel":
		if b, err := os.ReadFile(filepath.Join(ifcfgDir, "ifcfg-"+src)); err == nil {
			txt := strings.ToLower(string(b))
			if strings.Contains(txt, "bootproto=\"dhcp\"") || strings.Contains(txt, "bootproto=dhcp") {
				dhcp = true
			} else if strings.Contains(txt, "bootproto=\"none\"") || strings.Contains(txt, "bootproto=none") ||
				strings.Contains(txt, "bootproto=\"static\"") || strings.Contains(txt, "bootproto=static") {
				dhcp = false
			}
		}
	case "debian":
		if b, err := os.ReadFile(interfacesF); err == nil {
			inStanza := false
			for _, line := range strings.Split(string(b), "\n") {
				f := strings.Fields(strings.TrimSpace(line))
				if len(f) >= 3 && f[0] == "iface" && f[1] == src {
					inStanza = true
					dhcp = f[2] == "dhcp"
					break
				}
			}
			_ = inStanza
		}
	}
	if ip == "" {
		dhcp = true
	}
	gw := ""
	if out, err := run("ip", "route", "show", "default"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			for i := 0; i+1 < len(f); i++ {
				if f[i] == "via" && isValidIPv4(f[i+1]) {
					gw = f[i+1]
					break
				}
			}
			if gw != "" {
				break
			}
		}
	}
	return dhcp, ip, mask, gw
}

func bondCurrentIPv6(src string) (string, string) {
	addr := ""
	if out, err := run("ip", "-6", "-o", "addr", "show", "dev", src, "scope", "global"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			for _, x := range f {
				if strings.Contains(x, "/") && strings.Contains(x, ":") {
					addr = x
					break
				}
			}
			if addr != "" {
				break
			}
		}
	}
	gw := ""
	if out, err := run("ip", "-6", "route", "show", "default"); err == nil {
		f := strings.Fields(out)
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "via" {
				gw = f[i+1]
				break
			}
		}
	}
	return addr, gw
}

func bondMasterUsable(name string) bool {
	if !bondIsMaster(name) {
		return false
	}
	data, err := os.ReadFile("/proc/net/bonding/" + name)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "MII Status: up")
}

func bondQuickSource(name string, slaves []string) string {
	if bondIfaceExists(name) && (!bondIsMaster(name) || bondMasterUsable(name)) {
		return name
	}
	entries, _ := os.ReadDir("/sys/class/net")
	for _, e := range entries {
		n := e.Name()
		if n == name || !bondIsMaster(n) {
			continue
		}
		if bondMasterUsable(n) {
			return n
		}
	}
	if bondIfaceExists(name) {
		return name
	}
	if len(slaves) > 0 {
		return slaves[0]
	}
	return name
}

func bondQuickSettings(name string, slaves []string, renameFrom, renameTo, renameMAC string, renames []bondRename) bondSettings {
	src := bondQuickSource(name, slaves)
	c := bondSettings{
		name:       name,
		slaves:     slaves,
		mode:       "active-backup",
		mac:        bondCurrentMAC(src),
		renameFrom: renameFrom,
		renameTo:   renameTo,
		renameMAC:  renameMAC,
		renames:    renames,
	}
	if bondIsMaster(src) {
		if m := bondCurrentMode(src); m != "" {
			c.mode = m
		}
	}
	c.dhcp, c.ip, c.netmask, c.gateway = bondCurrentIPv4(src)
	dns := readResolvConfDNS()
	for _, d := range dns {
		if !usableNameserver(d) {
			continue
		}
		if c.dns1 == "" {
			c.dns1 = d
		} else if c.dns2 == "" && d != c.dns1 {
			c.dns2 = d
		}
	}
	c.v6addr, c.v6gw = bondCurrentIPv6(src)
	c.ipv6 = c.v6addr != ""
	return c
}

func bondConfig() {
	fmt.Println("===================== NETWORK CONFIG (bond/eth0) =====================")
	nics := bondCandidates()
	if len(nics) < 1 {
		fmt.Println("ERROR: no physical NIC found for bond/single-NIC mode.")
		pause()
		return
	}
	fmt.Println("Physical interfaces:")
	for i, n := range nics {
		fmt.Printf("  %d. %-16s %s\n", i+1, n, nicLinkLabel(n))
	}
	var slaves []string
	for {
		sel, intr := ask("Select 1 or more interfaces (space separated, e.g. 1 or 1 2): ")
		if intr {
			return
		}
		slaves = nil
		seen := map[int]bool{}
		ok := true
		for _, p := range strings.Fields(sel) {
			n, err := strconv.Atoi(p)
			if err != nil || n < 1 || n > len(nics) {
				ok = false
				break
			}
			if seen[n] {
				continue
			}
			seen[n] = true
			slaves = append(slaves, nics[n-1])
		}
		if ok && len(slaves) >= 1 {
			break
		}
		fmt.Println("ERROR: choose at least one interface by number.")
	}
	// Stable member naming: if the operator selects 6 5 but the interfaces
	// are already eth1/eth2, don't create a rename cycle. Sort before
	// assigning eth1..ethN.
	sort.Strings(slaves)
	if len(slaves) == 1 {
		fmt.Println("NOTE: single-NIC mode selected - no link redundancy; a one-slave bond will be created.")
	}
	name, intr := bondPrompt("Bond interface name", "eth0")
	if intr {
		return
	}
	if !bondNameOK(name) {
		fmt.Println("ERROR: invalid interface name (max 15 chars: letters, digits, . _ -).")
		pause()
		return
	}
	// Member naming: bond is eth0, selected members become eth1..ethN.
	// Do not silently overwrite an unrelated existing interface.
	renames := []bondRename{}
	targetWasSlave := false
	for _, s := range slaves {
		if s == name {
			targetWasSlave = true
		}
	}
	for i, s := range slaves {
		d := fmt.Sprintf("eth%d", i+1)
		if d == name {
			fmt.Printf("ERROR: member name %s conflicts with bond name.\n", d)
			pause()
			return
		}
		if d == s {
			continue
		}
		if bondIfaceExists(d) {
			if bondIsMaster(d) {
				fmt.Printf("ERROR: %s is a bond master and cannot be moved automatically.\n", d)
				pause()
				return
			}
			// Make room for the fixed eth1..ethN names. The occupying
			// physical interface is renamed persistently before the member
			// rename; unrelated configuration is backed up.
			moveTo := bondFreeRename(d)
			renames = append(renames, bondRename{from: d, to: moveTo, mac: readFileTrim("/sys/class/net/" + d + "/address")})
			fmt.Printf("NOTE: occupied %s -> %s\n", d, moveTo)
		}
		renames = append(renames, bondRename{from: s, to: d, mac: readFileTrim("/sys/class/net/" + s + "/address")})
		slaves[i] = d
	}
	if len(renames) > 0 {
		for _, r := range renames {
			fmt.Printf("NOTE: member %s -> %s\n", r.from, r.to)
		}
	}
	renameFrom, renameTo := "", ""
	renameMAC := ""
	if targetWasSlave {
		// The selected physical name is being renamed to eth1.., so eth0
		// becomes free without a separate eth0 -> eth0old rename.
	} else if bondIfaceExists(name) && !bondIsMaster(name) {
		// The target name is occupied by an unselected physical NIC. Move it
		// aside automatically so a re-run of the bond menu is never blocked.
		renameFrom = name
		renameTo = bondFreeRename(name)
		renameMAC = readFileTrim("/sys/class/net/" + name + "/address")
		fmt.Printf("NOTE: %s is occupied; renaming it to %s before creating bond %s.\n", name, renameTo, name)
	}
	quick := bondConfirmDefaultYes("Quick config: keep current IPv4/MAC/DNS/mode")
	var c bondSettings
	if quick {
		c = bondQuickSettings(name, slaves, renameFrom, renameTo, renameMAC, renames)
	} else {
		mac, intr := bondPrompt("Bond MAC address (blank = keep hardware MAC)", "")
		if intr {
			return
		}
		if !bondMACOK(mac) {
			fmt.Println("ERROR: invalid MAC address, expected aa:bb:cc:dd:ee:ff.")
			pause()
			return
		}
		fmt.Println("Bond mode:")
		fmt.Println("  1. 802.3ad LACP (default)")
		fmt.Println("  2. active-backup")
		fmt.Println("  3. balance-rr")
		modeSel, intr := bondPrompt("Select mode", "1")
		if intr {
			return
		}
		mode := "802.3ad"
		switch modeSel {
		case "2":
			mode = "active-backup"
		case "3":
			mode = "balance-rr"
		}
		fmt.Println("IPv4 mode:")
		fmt.Println("  1. static (default)")
		fmt.Println("  2. DHCP")
		ipSel, intr := bondPrompt("Select IPv4 mode", "1")
		if intr {
			return
		}
		c = bondSettings{name: name, slaves: slaves, mode: mode, mac: mac, dhcp: ipSel == "2",
			renameFrom: renameFrom, renameTo: renameTo, renameMAC: renameMAC, renames: renames}
		if !c.dhcp {
			ip, mask, ok := bondReadIPv4("")
			if !ok {
				return
			}
			c.ip, c.netmask = ip, mask
			c.gateway = bondReadGateway(ip, mask, "")
			c.dns1, c.dns2 = bondReadDNS()
		}
		fmt.Println()
		v6, v6addr, v6gw, ok := bondReadIPv6()
		if !ok {
			return
		}
		c.ipv6, c.v6addr, c.v6gw = v6, v6addr, v6gw
	}
	fmt.Println()
	fmt.Printf("Bond %s: %s\n", c.name, strings.Join(c.slaves, " + "))
	fmt.Printf("Mode: %s  MAC: %s  IPv4: %s  IPv6: %s\n", c.mode, func() string {
		if c.mac == "" {
			return "auto"
		}
		return c.mac
	}(), func() string {
		if c.dhcp {
			return "DHCP"
		}
		return c.ip + "/" + c.netmask
	}(), func() string {
		if !c.ipv6 {
			return "off"
		}
		return c.v6addr
	}())

	if netBackend == "debian" && !ensureIfenslave() {
		pause()
		return
	}
	bak := bondBackup(c)
	if c.renameFrom != "" && !bondRenameExisting(c) {
		bondRestore(bak, c)
		pause()
		return
	}
	if !bondRenameMembers(c) {
		bondRestore(bak, c)
		pause()
		return
	}
	var err error
	switch netBackend {
	case "rhel":
		err = bondWriteRHEL(c, isNMActive())
	case "debian":
		err = bondWriteDebian(c)
	case "netplan":
		err = bondWriteNetplan(c)
	default:
		err = fmt.Errorf("unsupported network backend: %s", netBackend)
	}
	if err != nil {
		fmt.Printf("ERROR: writing bond config failed: %v\n", err)
		bondRestore(bak, c)
		pause()
		return
	}
	fmt.Println("Applying bond configuration ...")
	if !bondApply(c) {
		if c.mode == "802.3ad" {
			fmt.Println("FAILED: LACP bond has no active slave; check the switch LACP/port-channel.")
		} else {
			fmt.Println("FAILED: bond link/MII/active slave is not ready - restoring previous configuration.")
		}
		bondRestore(bak, c)
		pause()
		return
	}
	fmt.Println("OK: bond configuration applied.")
	bondPrintStatus(c)
	fmt.Printf("Backup: %s\n", bak)
	pause()
}
