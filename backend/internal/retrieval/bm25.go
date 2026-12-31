package retrieval

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/uca-spider/tanya-pasal/backend/internal/model"
)

// QueryBM25 mencari kandidat dengan full-text search PostgreSQL.
//
// Plainto_tsquery menggabungkan semua kata dengan AND, sehingga pertanyaan
// bahasa alami hampir selalu tidak cocok karena memuat kata seperti "berapa"
// atau "saya". Operator AND karena itu diganti OR sebelum ts_rank dihitung.
// Peringkat tetap memakai ts_rank pada kolom tsv yang sudah di-stem bahasa
// Indonesia; skor mentah inilah yang dibandingkan dengan ambang BM25.
const QueryBM25 = `
WITH q AS (
    SELECT replace(plainto_tsquery('indonesian', $1)::text, ' & ', ' | ')::tsquery AS tsq
)
SELECT p.id, p.status, ts_rank(p.tsv, q.tsq) AS skor
FROM pasal p CROSS JOIN q
WHERE q.tsq <> ''::tsquery
  AND p.tsv @@ q.tsq
ORDER BY skor DESC, p.id ASC
LIMIT $2
`

// QueryBM25TanpaDicabut sama dengan QueryBM25 tetapi mengeluarkan pasal
// berstatus dicabut di sisi database supaya kandidat berlaku tidak tergeser
// oleh aturan lama yang jumlahnya banyak.
const QueryBM25TanpaDicabut = `
WITH q AS (
    SELECT replace(plainto_tsquery('indonesian', $1)::text, ' & ', ' | ')::tsquery AS tsq
)
SELECT p.id, p.status, ts_rank(p.tsv, q.tsq) AS skor
FROM pasal p CROSS JOIN q
WHERE q.tsq <> ''::tsquery
  AND p.tsv @@ q.tsq
  AND p.status <> 'dicabut'
ORDER BY skor DESC, p.id ASC
LIMIT $2
`

// BarisQuery adalah bagian pgx.Rows yang dipakai pencarian BM25.
type BarisQuery interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

// Queryer menjalankan query yang mengembalikan baris.
type Queryer interface {
	Query(ctx context.Context, sql string, args ...any) (BarisQuery, error)
}

type pgxQueryer struct {
	pool *pgxpool.Pool
}

func (q pgxQueryer) Query(ctx context.Context, sql string, args ...any) (BarisQuery, error) {
	rows, err := q.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// PencariBM25Postgres menjalankan QueryBM25 pada PostgreSQL.
type PencariBM25Postgres struct {
	queryer Queryer
	timeout time.Duration
}

// NewPencariBM25Postgres membungkus pool PostgreSQL sebagai pencari BM25.
// Timeout opsional dipakai sebagai batas waktu per query.
func NewPencariBM25Postgres(pool *pgxpool.Pool, timeout ...time.Duration) *PencariBM25Postgres {
	pencari := &PencariBM25Postgres{queryer: pgxQueryer{pool: pool}}
	if len(timeout) > 0 && timeout[0] > 0 {
		pencari.timeout = timeout[0]
	}
	return pencari
}

// Cari mengembalikan kandidat yang cocok, terurut skor menurun.
func (p *PencariBM25Postgres) Cari(
	ctx context.Context, query string, topK int, opsi OpsiCari,
) ([]model.HasilBM25, error) {
	if p.timeout > 0 {
		var batal context.CancelFunc
		ctx, batal = context.WithTimeout(ctx, p.timeout)
		defer batal()
	}
	sql := QueryBM25
	if opsi.TanpaDicabut {
		sql = QueryBM25TanpaDicabut
	}
	rows, err := p.queryer.Query(ctx, sql, query, topK)
	if err != nil {
		return nil, fmt.Errorf("retrieval bm25: %w", err)
	}
	defer rows.Close()

	hasil := make([]model.HasilBM25, 0, topK)
	for rows.Next() {
		var item model.HasilBM25
		if err := rows.Scan(&item.PasalID, &item.Status, &item.Skor); err != nil {
			return nil, fmt.Errorf("retrieval bm25 scan: %w", err)
		}
		hasil = append(hasil, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("retrieval bm25 rows: %w", err)
	}
	return hasil, nil
}
