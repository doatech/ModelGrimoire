package fsx

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestPrivateFileHasOnlyTheUserAndSystem(t *testing.T) {
	name := filepath.Join(t.TempDir(), "secrets.dat")
	if err := WritePrivateAtomic(name, []byte("s3cret")); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// Protected (nothing inherited), and exactly this user and SYSTEM. Both
	// sides go through Windows' own rendering, which may name a well-known
	// account by its alias (LA for the built-in Administrator) instead of its SID.
	want, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;FA;;;SY)")
	if err != nil {
		t.Fatal(err)
	}
	if got := sd.String(); got != want.String() {
		t.Fatalf("access list = %s, want %s", got, want)
	}
}

func TestOthersCanChangeReadsTheAccessList(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	own := "(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	for _, tc := range []struct {
		name, dacl string
		want       bool
	}{
		{"the person, SYSTEM and Administrators", own, false},
		{"Users may read", own + "(A;OICI;0x1200a9;;;BU)", false},
		{"Users may modify", own + "(A;OICI;0x1301bf;;;BU)", true},
		{"Authenticated Users may add folders, as on a drive root", own + "(A;;0x4;;;AU)", true},
		{"Everyone may change the files made there", own + "(A;OIIO;FA;;;WD)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			sd, err := windows.SecurityDescriptorFromString("D:P" + tc.dacl)
			if err != nil {
				t.Fatal(err)
			}
			dacl, _, err := sd.DACL()
			if err != nil {
				t.Fatal(err)
			}
			if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
				windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
				t.Fatal(err)
			}
			got, err := OthersCanChange(dir)
			if err != nil || got != tc.want {
				t.Fatalf("OthersCanChange = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestOthersCannotChangeAFolderInTheProfile(t *testing.T) {
	local, err := os.UserCacheDir() // %LOCALAPPDATA%, where the data folder goes by default
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(local, "grimoire-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if got, err := OthersCanChange(dir); err != nil || got {
		t.Fatalf("OthersCanChange = %v, %v; want false", got, err)
	}
}

// allowed lists the accounts an access list lets in, by SID.
func allowed(t *testing.T, path string) []string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		t.Fatalf("%s has no access list: %v", path, err)
	}
	var sids []string
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatal(err)
		}
		if ace.Header.AceType == windows.ACCESS_ALLOWED_ACE_TYPE {
			sids = append(sids, (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String())
		}
	}
	slices.Sort(sids)
	return slices.Compact(sids)
}

func TestMkdirPrivateLetsInOnlyTheUserAndSystem(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"S-1-5-18", user.User.Sid.String()}
	slices.Sort(want)

	// The folder above lets everyone in, as a drive root lets every user.
	parent := t.TempDir()
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, _ := sd.DACL()
	if err := windows.SetNamedSecurityInfo(parent, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}

	// A new folder, and what is made in it.
	dir := filepath.Join(parent, "webview2")
	if err := MkdirPrivate(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "History"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, filepath.Join(dir, "History")} {
		if got := allowed(t, p); !slices.Equal(got, want) {
			t.Fatalf("%s lets in %v, want %v", p, got, want)
		}
	}

	// A folder made earlier with the access of the one above, holding a file.
	old := filepath.Join(parent, "old")
	if err := os.MkdirAll(filepath.Join(old, "Default"), 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(old, "Default", "Session Storage")
	if err := os.WriteFile(inside, []byte("token"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := allowed(t, inside); slices.Equal(got, want) {
		t.Fatal("the test file is private already")
	}
	for range 2 { // the second time there is nothing to change
		if err := MkdirPrivate(old); err != nil {
			t.Fatal(err)
		}
		if got := allowed(t, inside); !slices.Equal(got, want) {
			t.Fatalf("a file already there lets in %v, want %v", got, want)
		}
	}
}

func TestOthersCanChangeAFolderWithNoAccessList(t *testing.T) {
	dir := t.TempDir()
	// A NULL access list lets everyone in, as on FAT and exFAT drives.
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := OthersCanChange(dir); err != nil || !got {
		t.Fatalf("OthersCanChange = %v, %v; want true", got, err)
	}
}

// A model being hashed can be renamed, moved or deleted by another app.
func TestAFileOpenToReadCanBeRenamedAndDeleted(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "model.safetensors")
	if err := os.WriteFile(name, []byte("tensors"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := OpenRead(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	moved := filepath.Join(dir, "moved.safetensors")
	if err := os.Rename(name, moved); err != nil {
		t.Fatalf("renaming a file open to read: %v", err)
	}
	if err := os.Remove(moved); err != nil {
		t.Fatalf("deleting a file open to read: %v", err)
	}
}
