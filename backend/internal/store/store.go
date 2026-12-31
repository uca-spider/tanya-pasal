// Package store mengakses PostgreSQL untuk pasal dan log chat.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrPasalTidakDitemukan dikembalikan bila pasal_id tidak ada di database.
var ErrPasalTidakDitemukan = errors.New("pasal tidak ditemukan")

// Store membungkus pool PostgreSQL yang dipakai backend.
type Store struct {
	pool    *pgxpool.Pool
	timeout time.Duration
}

// Opsi mengatur perilaku Store.
type Opsi func(*Store)

// DenganTimeout memasang batas waktu per query supaya Postgres yang macet
// tidak menahan permintaan HTTP sampai timeout Cloud Run.
func DenganTimeout(timeout time.Duration) Opsi {
	return func(s *Store) {
		if timeout > 0 {
			s.timeout = timeout
		}
	}
}

// New membuat Store dari pool PostgreSQL.
func New(pool *pgxpool.Pool, opsi ...Opsi) (*Store, error) {
	if pool == nil {
		return nil, fmt.Errorf("store: pool postgres wajib diisi")
	}
	store := &Store{pool: pool}
	for _, fn := range opsi {
		if fn != nil {
			fn(store)
		}
	}
	return store, nil
}

func (s *Store) denganBatas(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.timeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, s.timeout)
}
