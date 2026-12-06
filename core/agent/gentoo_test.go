package agent

import (
	"os"
	"strings"
	"testing"

	"github.com/uidbz/anneal/core/config"
)

func TestGentooAtomValidation(t *testing.T) {
	valid := []string{"app-misc/hello", "=sys-devel/gcc-15.2.0", ">=dev-lang/go-1.27", "app-misc/hello[doc]", "@world", "@system"}
	for _, s := range valid {
		if !validGentooAtom(s) {
			t.Errorf("%q rejected", s)
		}
	}
	invalid := []string{"", "-rf", "app-misc/hello;rm", "$(x)", "a b"}
	for _, s := range invalid {
		if validGentooAtom(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestGentooPreflightAndArgs(t *testing.T) {
	dir := t.TempDir()
	source := dir + "/source"
	overlay := dir + "/overlay"
	binpkg := dir + "/binpkgs"
	distfiles := dir + "/distfiles"
	for _, d := range []string{source + "/var/cache/binpkgs", source + "/var/cache/distfiles", overlay, binpkg, distfiles} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root := config.GentooRoot{
		Name: "muslos", Source: source, OverlayDir: overlay,
		BinpkgDir: binpkg, DistfilesDir: distfiles,
	}
	r := &Runner{cfg: &config.Config{Gentoo: config.Gentoo{
		Enabled: true, BwrapPath: "/bin/true", TimeoutS: 10, TmpfsMB: 256,
		Roots: []config.GentooRoot{root},
	}}}
	text, err := r.gentooPreflight(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "ACL mode") || !strings.Contains(text, "muslos") {
		t.Fatalf("preflight: %s", text)
	}
	p, err := r.gentooPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	args, err := gentooBwrapArgs(r.cfg.Gentoo, root, p, "build", []string{"app-misc/hello"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--overlay-src " + source,
		"--overlay " + overlay + "/upper " + overlay + "/work /",
		"--uid 0 --gid 0",
		"--bind " + binpkg + " /var/cache/binpkgs",
		"--bind " + distfiles + " /var/cache/distfiles",
		"--dir /var/log/portage --bind " + overlay + "/logs /var/log/portage",
		"--unshare-all --unshare-user --disable-userns",
		"--setenv FEATURES -userpriv -usersandbox -userfetch -usersync buildpkg",
		"--setenv PORTAGE_LOGDIR /var/log/portage",
		"--buildpkgonly --oneshot --autounmask-continue=y app-misc/hello",
		"--uid 0",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args missing %q\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "/bin/sh") || strings.Contains(joined, "bash -c") {
		t.Fatalf("args use a shell: %s", joined)
	}
}

func TestGentooSyncAndNoAutounmask(t *testing.T) {
	root := config.GentooRoot{
		Name: "muslos", Source: "/real/muslos", Base: "/clone/muslos",
		OverlayDir: "/state/gentoo/muslos", BinpkgDir: "/binhost/muslos",
		DistfilesDir: "/clone/muslos/usr/portage/distfiles",
	}
	r := &Runner{cfg: &config.Config{Gentoo: config.Gentoo{Enabled: true}}}
	p, err := r.gentooPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	args, err := gentooBwrapArgs(r.cfg.Gentoo, root, p, "sync", nil)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "/usr/sbin/emaint sync --auto") {
		t.Fatalf("sync args:\n%s", joined)
	}
	if !strings.Contains(joined, "--setenv EIX_SYNC_RUNNING 1") {
		t.Fatalf("sync does not skip the eix postsync hook:\n%s", joined)
	}
	if strings.Contains(joined, "/usr/bin/emerge") {
		t.Fatalf("sync used emerge:\n%s", joined)
	}

	args, err = gentooBwrapArgs(r.cfg.Gentoo, root, p, "bootstrap", nil)
	if err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(args, " ")
	if !strings.Contains(joined, "/usr/bin/emerge --oneshot --autounmask-continue=y sys-apps/portage") {
		t.Fatalf("bootstrap args:\n%s", joined)
	}
	if strings.Contains(joined, "--buildpkgonly") {
		t.Fatalf("bootstrap must merge, not buildpkgonly:\n%s", joined)
	}

	root.NoAutounmask = true
	args, err = gentooBwrapArgs(r.cfg.Gentoo, root, p, "build", []string{"app-misc/hello"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(args, " "), "--autounmask-continue") {
		t.Fatalf("no_autounmask still passed the flag")
	}
}

func TestRemoveAllForce(t *testing.T) {
	work := t.TempDir() + "/work"
	nested := work + "/work"
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(nested, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(nested, 0o755) })
	if err := removeAllForce(work); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(work); !os.IsNotExist(err) {
		t.Fatalf("work dir still exists: %v", err)
	}
}

func TestGentooTailText(t *testing.T) {
	path := t.TempDir() + "/build.log"
	if err := os.WriteFile(path, []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := tailText(path, 2, 1<<10); got != "two\nthree" {
		t.Fatalf("tail = %q", got)
	}
	if got := tailText(path, 10, 8); got != "three" {
		t.Fatalf("byte tail = %q", got)
	}
}

func TestGentooOverlayUsesCloneAsLower(t *testing.T) {
	root := config.GentooRoot{
		Name: "muslos", Source: "/real/muslos", Base: "/clone/muslos",
		OverlayDir: "/state/gentoo/muslos", BinpkgDir: "/binhost/muslos",
		DistfilesDir: "/clone/muslos/usr/portage/distfiles",
	}
	r := &Runner{cfg: &config.Config{Gentoo: config.Gentoo{Enabled: true}}}
	p, err := r.gentooPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	args, err := gentooBwrapArgs(r.cfg.Gentoo, root, p, "pretend", []string{"app-misc/hello"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--overlay-src /clone/muslos --overlay /state/gentoo/muslos/upper /state/gentoo/muslos/work /") {
		t.Fatalf("clone is not the overlay lower:\n%s", joined)
	}
	if strings.Contains(joined, "--overlay-src /real/muslos") {
		t.Fatalf("source used as lower despite base:\n%s", joined)
	}
}

func TestLimitedBuffer(t *testing.T) {
	var b limitedBuffer
	b.max = 6
	b.Write([]byte("abcdef"))
	b.Write([]byte("gh"))
	if got := b.String(); got != "cdefgh" {
		t.Fatalf("buffer = %q", got)
	}
}
