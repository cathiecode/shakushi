package main

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"time"

	bolt "go.etcd.io/bbolt"
)

type observationConfig struct {
	DB         string `json:"db"`
	MaxAge     int64  `json:"max_age"`
	MaxEntries int    `json:"max_entries"`
}

type boltStore struct{ observationConfig }

func (cfg observationConfig) openDB() (*bolt.DB, error) {
	db, err := bolt.Open(cfg.DB, 0600, &bolt.Options{Timeout: 3 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open observation DB %q: %w", cfg.DB, err)
	}
	return db, nil
}

// Check access at startup without holding a lock while waiting for input or inference.
func newBoltStore(cfg observationConfig) (*boltStore, error) {
	db, err := cfg.openDB()
	if err != nil {
		return nil, err
	}
	if err := db.Close(); err != nil {
		return nil, fmt.Errorf("close observation DB %q: %w", cfg.DB, err)
	}

	return &boltStore{cfg}, nil
}

// Hold the database lock only during a single observation, never during an API call.
// Values contain an 8-byte observation timestamp followed by the original stdout.
func (o *boltStore) Swap(key []byte, body string, now int64) (PreviousObservation, error) {
	var prev PreviousObservation
	db, err := o.openDB()
	if err != nil {
		return prev, err
	}
	err = db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("shakushi.observations.v1"))
		if err != nil {
			return err
		}
		type entry struct {
			key []byte
			at  int64
		}
		var others []entry
		var remove [][]byte
		err = b.ForEach(func(k, v []byte) error {
			if len(v) < 8 {
				return errors.New("invalid observation record")
			}
			at := int64(binary.BigEndian.Uint64(v))
			expired := (now-at)/int64(time.Second) >= o.MaxAge
			switch {
			case bytes.Equal(k, key):
				prev.Expired = expired
				if !expired {
					prev.Body, prev.Found = string(v[8:]), true
				}
			case expired:
				remove = append(remove, bytes.Clone(k))
			default:
				others = append(others, entry{bytes.Clone(k), at})
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(others) >= o.MaxEntries {
			slices.SortFunc(others, func(a, b entry) int { return cmp.Compare(a.at, b.at) })
			for _, e := range others[:len(others)-o.MaxEntries+1] {
				remove = append(remove, e.key)
			}
		}
		for _, k := range remove {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
		return b.Put(key, append(binary.BigEndian.AppendUint64(nil, uint64(now)), body...))
	})
	if err := errors.Join(err, db.Close()); err != nil {
		return prev, fmt.Errorf("update observation DB %q: %w", o.DB, err)
	}
	return prev, nil
}
