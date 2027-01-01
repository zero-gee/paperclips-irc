package store

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"paperclips-irc/internal/game"
)

const (
	snapshotMagic   = "PCLP"
	snapshotVersion = uint32(1)
	headerSize      = 12 // 4 magic + 4 version + 4 crc32
	primaryFile     = "state.pclp"
	backupFile      = "state.pclp.bak"
	tempFile        = "state.pclp.tmp"
)

var (
	ErrCorruptSnapshot = errors.New("corrupt snapshot file")

	payloadBufPool = sync.Pool{
		New: func() any {
			var b bytes.Buffer
			b.Grow(256 << 10)
			return &b
		},
	}
	gzipWriterPool = sync.Pool{
		New: func() any {
			gw, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
			return gw
		},
	}
)

type persistSaveEnvelope struct {
	SavedAt int64         `json:"saved_at"`
	Players []game.Player `json:"players"`
	Banned  []string      `json:"banned,omitempty"`
}

type persistEnvelope struct {
	SavedAt int64          `json:"saved_at"`
	Players []*game.Player `json:"players"`
	Banned  []string       `json:"banned,omitempty"`
}

// Save writes an atomic, CRC32-verified, gzipped JSON snapshot to dataDir/state.pclp.
// Uses pooled compression buffers and a flat value slice to minimize allocations.
func (s *ShardedStore) Save(dataDir string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("mkdir %q: %w", dataDir, err)
	}

	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	// Capture generation before snapshotting so concurrent writes during Save stay dirty.
	gen := s.dirtyGen.Load()

	s.snapBuf = s.snapshotPlayersInto(s.snapBuf)
	env := persistSaveEnvelope{
		SavedAt: time.Now().Unix(),
		Players: s.snapBuf,
		Banned:  s.BannedList(),
	}

	payload := payloadBufPool.Get().(*bytes.Buffer)
	payload.Reset()
	if need := len(env.Players) * 140; payload.Cap() < need {
		payload.Grow(need)
	}
	defer payloadBufPool.Put(payload)

	gw := gzipWriterPool.Get().(*gzip.Writer)
	gw.Reset(payload)
	if err := json.NewEncoder(gw).Encode(&env); err != nil {
		_ = gw.Close()
		gzipWriterPool.Put(gw)
		return fmt.Errorf("encode snapshot: %w", err)
	}
	if err := gw.Close(); err != nil {
		gzipWriterPool.Put(gw)
		return fmt.Errorf("close gzip: %w", err)
	}
	gzipWriterPool.Put(gw)

	compressed := payload.Bytes()
	checksum := crc32.ChecksumIEEE(compressed)

	var header [headerSize]byte
	copy(header[0:4], snapshotMagic)
	binary.BigEndian.PutUint32(header[4:8], snapshotVersion)
	binary.BigEndian.PutUint32(header[8:12], checksum)

	tmpPath := filepath.Join(dataDir, tempFile)
	finalPath := filepath.Join(dataDir, primaryFile)
	bakPath := filepath.Join(dataDir, backupFile)

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open temp snapshot: %w", err)
	}
	if _, err := f.Write(header[:]); err != nil {
		_ = f.Close()
		return fmt.Errorf("write header: %w", err)
	}
	if _, err := f.Write(compressed); err != nil {
		_ = f.Close()
		return fmt.Errorf("write payload: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("fsync snapshot: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close snapshot: %w", err)
	}

	// Crash-safe backup: link existing primary to backup WITHOUT removing primary first.
	if _, err := os.Stat(finalPath); err == nil {
		_ = os.Remove(bakPath)
		if err := os.Link(finalPath, bakPath); err != nil {
			// Fallback best-effort copy if hardlinks are unsupported on filesystem.
			if raw, rerr := os.ReadFile(finalPath); rerr == nil {
				_ = os.WriteFile(bakPath, raw, 0o600)
			}
		}
	}

	if err := os.Rename(tmpPath, finalPath); err != nil {
		return fmt.Errorf("rename snapshot: %w", err)
	}

	// Fsync directory to make rename durable on POSIX filesystems.
	if d, err := os.Open(dataDir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}

	s.savedGen.Store(gen)
	return nil
}

// Load restores players and bans from dataDir/state.pclp, falling back to
// state.pclp.bak if the primary file is missing or corrupt.
func (s *ShardedStore) Load(dataDir string) (loadedPlayers int, usedBackup bool, err error) {
	primaryPath := filepath.Join(dataDir, primaryFile)
	bakPath := filepath.Join(dataDir, backupFile)

	env, err := readSnapshotFile(primaryPath)
	if err == nil {
		n := s.applyEnvelope(env)
		return n, false, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		if envBak, bakErr := readSnapshotFile(bakPath); bakErr == nil {
			n := s.applyEnvelope(envBak)
			return n, true, nil
		}
		return 0, false, nil
	}

	envBak, bakErr := readSnapshotFile(bakPath)
	if bakErr != nil {
		return 0, false, fmt.Errorf("primary corrupt (%v) and backup failed (%v)", err, bakErr)
	}
	n := s.applyEnvelope(envBak)
	return n, true, nil
}

func (s *ShardedStore) applyEnvelope(env *persistEnvelope) int {
	loaded := 0
	for _, p := range env.Players {
		if p == nil || p.Account == "" {
			continue
		}
		if err := s.SeedPlayer(p); err == nil {
			loaded++
		}
	}
	if len(env.Banned) > 0 {
		s.banMu.Lock()
		for _, b := range env.Banned {
			s.banned[normAccount(b)] = struct{}{}
		}
		s.banMu.Unlock()
	}
	s.MarkClean()
	return loaded
}

const maxCompressedSnapshotBytes = 64 << 20 // 64 MB

func readSnapshotFile(path string) (*persistEnvelope, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxCompressedSnapshotBytes {
		return nil, fmt.Errorf("%w: file exceeds max compressed size (%d bytes)", ErrCorruptSnapshot, info.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) < headerSize {
		return nil, fmt.Errorf("%w: file too short", ErrCorruptSnapshot)
	}
	if string(data[0:4]) != snapshotMagic {
		return nil, fmt.Errorf("%w: bad magic", ErrCorruptSnapshot)
	}
	ver := binary.BigEndian.Uint32(data[4:8])
	if ver != snapshotVersion {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrCorruptSnapshot, ver)
	}
	wantCRC := binary.BigEndian.Uint32(data[8:12])
	payload := data[headerSize:]
	if gotCRC := crc32.ChecksumIEEE(payload); gotCRC != wantCRC {
		return nil, fmt.Errorf("%w: crc32 mismatch (want %08x got %08x)", ErrCorruptSnapshot, wantCRC, gotCRC)
	}

	gr, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("%w: gzip open: %v", ErrCorruptSnapshot, err)
	}
	defer gr.Close()

	// Cap decompressed read to 128 MB to defend against corrupt/malicious zip bombs.
	limited := io.LimitReader(gr, 128<<20)
	var env persistEnvelope
	if err := json.NewDecoder(limited).Decode(&env); err != nil {
		return nil, fmt.Errorf("%w: json decode: %v", ErrCorruptSnapshot, err)
	}
	return &env, nil
}
