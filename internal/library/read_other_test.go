//go:build !windows

package library

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// The thumbnails folder and each picture kept in it are made the person's
// alone (0700, 0600): the pictures are of their models.
func TestAHeadersThumbnailIsKeptPrivate(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	j := `{"__metadata__":{"modelspec.architecture":"stable-diffusion-xl-v1-base/lora","modelspec.thumbnail":"data:image/png;base64,` + png +
		`"},"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[2],"data_offsets":[0,4]}}`
	f.file(t, "models/loras/thumb.safetensors", append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...), 1, 2, 3, 4))
	f.scan(t)
	m := f.byRel(t, "loras/thumb.safetensors")
	dir := filepath.Join(f.cache, "thumbnails")
	for name, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, m.FP+".png"): 0o600} {
		fi, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s is made %o, want %o", name, got, want)
		}
	}
}
