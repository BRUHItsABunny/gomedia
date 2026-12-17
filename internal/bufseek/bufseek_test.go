package bufseek

import (
	"bytes"
	"errors"
	"io"
	"math/rand"
	"testing"
)

type plain struct{ io.ReadSeeker }

type file struct {
	data []byte
	at   int64
}

func (f *file) Write(p []byte) (int, error) {
	if need := int(f.at) + len(p); need > len(f.data) {
		f.data = append(f.data, make([]byte, need-len(f.data))...)
	}
	f.at += int64(copy(f.data[f.at:], p))
	return len(p), nil
}

func (f *file) Seek(offset int64, whence int) (int64, error) {
	f.at = map[int]int64{io.SeekStart: 0, io.SeekCurrent: f.at, io.SeekEnd: int64(len(f.data))}[whence] + offset
	return f.at, nil
}

// Whatever is done to a buffered file, it has to give the same as one without a buffer.
func TestReader(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	data := make([]byte, 300_000)
	random.Read(data)
	want, got := bytes.NewReader(data), NewReader(plain{bytes.NewReader(data)})
	for i := 0; i < 5000; i++ {
		if random.Intn(2) == 0 {
			whence := random.Intn(3)
			offset := int64(random.Intn(80_000) - 40_000)
			if whence == io.SeekStart {
				offset = int64(random.Intn(len(data) + 100))
			}
			a, errA := want.Seek(offset, whence)
			b, errB := got.Seek(offset, whence)
			if (errA == nil) != (errB == nil) || (errA == nil && a != b) {
				t.Fatalf("seek %d: %d, %v, want %d, %v", i, b, errB, a, errA)
			}
			continue
		}
		size := []int{1, 100, 5000, 70_000, 290_000}[random.Intn(5)]
		a, b := make([]byte, size), make([]byte, size)
		n, errA := io.ReadFull(want, a)
		m, errB := io.ReadFull(got, b)
		if n != m || !errors.Is(errA, errB) || !bytes.Equal(a[:n], b[:m]) {
			t.Fatalf("read %d: %d, %v, want %d, %v", i, m, errB, n, errA)
		}
	}
}

func TestWriter(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	want, under := &file{}, &file{}
	got, err := NewWriter(under)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600; i++ {
		if random.Intn(10) == 0 {
			offset := int64(random.Intn(len(want.data) + 1))
			_, _ = want.Seek(offset, io.SeekStart)
			_, _ = got.Seek(offset, io.SeekStart)
		}
		data := make([]byte, []int{1, 100, 5000, 1_200_000}[random.Intn(4)]%(random.Intn(1_200_000)+1))
		random.Read(data)
		_, _ = want.Write(data)
		_, _ = got.Write(data)
		if a, _ := want.Seek(0, io.SeekCurrent); true {
			if b, _ := got.Seek(0, io.SeekCurrent); a != b {
				t.Fatalf("after write %d: at %d, want %d", i, b, a)
			}
		}
	}
	if err = got.Flush(); err != nil || !bytes.Equal(want.data, under.data) {
		t.Fatal("the contents differ", err)
	}
}
