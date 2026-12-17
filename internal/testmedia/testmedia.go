// Package testmedia makes the files that tests and benchmarks read. They are made by FFmpeg
// once, and kept in the folder for temporary files.
package testmedia

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	// HD is what most streams are: 30 seconds of 1080p at 8 Mbit/s.
	HD = "-f lavfi -i testsrc2=size=1920x1080:rate=30:duration=30,noise=alls=20:allf=t -f lavfi -i sine=frequency=440:sample_rate=48000:duration=30 " +
		"-c:v libx264 -preset veryfast -b:v 8M -maxrate 8M -bufsize 8M -g 60 -bf 2 -pix_fmt yuv420p -c:a aac -b:a 128k"
	// UHD has large frames: 10 seconds of 2160p at 60 Mbit/s.
	UHD = "-f lavfi -i testsrc2=size=3840x2160:rate=30:duration=10,noise=alls=20:allf=t -f lavfi -i sine=sample_rate=48000:duration=10 " +
		"-c:v libx264 -preset ultrafast -b:v 60M -maxrate 60M -bufsize 60M -g 60 -pix_fmt yuv420p -c:a aac -b:a 128k"
	// Small is for fuzzing and for tests that look at every byte.
	Small = "-f lavfi -i testsrc2=size=64x64:rate=10:duration=2 -f lavfi -i sine=duration=2 -c:v libx264 -g 10 -bf 2 -pix_fmt yuv420p -c:a aac"
	// SmallHEVC and SmallVP9 are Small in other codecs.
	SmallHEVC = "-f lavfi -i testsrc2=size=64x64:rate=10:duration=2 -f lavfi -i sine=duration=2 -c:v libx265 -x265-params log-level=error -g 10 -pix_fmt yuv420p -c:a aac"
	SmallVP9  = "-f lavfi -i testsrc2=size=64x64:rate=10:duration=2 -f lavfi -i sine=duration=2 -c:v libvpx-vp9 -deadline realtime -cpu-used 8 -g 10 -c:a libopus"
	VP9       = "-f lavfi -i testsrc2=size=1280x720:rate=30:duration=30,noise=alls=20:allf=t -f lavfi -i sine=duration=30 -c:v libvpx-vp9 -deadline realtime -cpu-used 8 -b:v 8M -g 60 -c:a libopus"
)

// Path returns the path of the file called name, which FFmpeg makes with args if it isn't
// there yet. The test is skipped without FFmpeg.
func Path(tb testing.TB, name, args string) string {
	tb.Helper()
	folder := filepath.Join(os.TempDir(), "gomedia-testmedia")
	path := filepath.Join(folder, name)
	if _, err := os.Stat(path); err == nil {
		return path
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		tb.Skip("ffmpeg is not installed")
	}
	if err := os.MkdirAll(folder, 0o750); err != nil {
		tb.Fatal(err)
	}
	// Under another name first, so that a half made file is never used.
	partial := filepath.Join(folder, "partial-"+name)
	command := exec.Command("ffmpeg", append(append([]string{"-y", "-loglevel", "error"}, strings.Fields(args)...), partial)...)
	if out, err := command.CombinedOutput(); err != nil {
		tb.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	if err := os.Rename(partial, path); err != nil {
		tb.Fatal(err)
	}
	return path
}

// Bytes returns the content of the file that Path returns.
func Bytes(tb testing.TB, name, args string) []byte {
	tb.Helper()
	data, err := os.ReadFile(Path(tb, name, args))
	if err != nil {
		tb.Fatal(err)
	}
	return data
}
