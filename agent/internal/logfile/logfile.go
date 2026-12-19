// Package logfile es un io.Writer que escribe en un archivo y lo rota por
// tamano: al superar Max bytes renombra el actual a "<archivo>.1" (se pierde el
// .1 anterior) y empieza uno nuevo. Asi el log nunca ocupa mas de ~2*Max.
package logfile

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

const DefaultMax = 5 << 20 // 5 MiB

type File struct {
	Path string
	Max  int64

	mu   sync.Mutex
	f    *os.File
	size int64
}

// Open abre (o crea) el archivo en modo append.
func Open(path string, max int64) (*File, error) {
	if max <= 0 {
		max = DefaultMax
	}
	l := &File{Path: path, Max: max}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *File) open() error {
	f, err := os.OpenFile(l.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, st.Size()
	return nil
}

func (l *File) rotate() error {
	if err := l.f.Close(); err != nil {
		return err
	}
	old := l.Path + ".1"
	if runtime.GOOS == "windows" {
		_ = os.Remove(old) // en Windows Rename no reemplaza
	}
	if err := os.Rename(l.Path, old); err != nil {
		// Si no se pudo renombrar, al menos truncar para no crecer sin limite.
		_ = os.Truncate(l.Path, 0)
	}
	return l.open()
}

func (l *File) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	if l.size > 0 && l.size+int64(len(p)) > l.Max {
		if err := l.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

func (l *File) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
