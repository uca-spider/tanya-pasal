package api

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	batasUmurEmber = 15 * time.Minute
	ambangBersih   = 1024
)

type ember struct {
	token    float64
	terakhir time.Time
}

type rateLimiter struct {
	mu           sync.Mutex
	lajuPerDetik float64
	burst        float64
	ember        map[string]*ember
}

func newRateLimiter(perMenit, burst int) *rateLimiter {
	if perMenit <= 0 {
		perMenit = 10
	}
	if burst <= 0 {
		burst = 3
	}
	return &rateLimiter{
		lajuPerDetik: float64(perMenit) / 60,
		burst:        float64(burst),
		ember:        make(map[string]*ember),
	}
}

// izinkan memakai token bucket per kunci. Waktu diterima sebagai argumen supaya
// pengujian tidak bergantung jam dinding.
func (l *rateLimiter) izinkan(kunci string, sekarang time.Time) bool {
	ok, _ := l.izinkanDenganTunggu(kunci, sekarang)
	return ok
}

// izinkanDenganTunggu mengembalikan apakah permintaan boleh lanjut dan berapa
// lama klien sebaiknya menunggu sebelum mencoba lagi bila ditolak.
func (l *rateLimiter) izinkanDenganTunggu(kunci string, sekarang time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.ember) > ambangBersih {
		for k, nilai := range l.ember {
			if sekarang.Sub(nilai.terakhir) > batasUmurEmber {
				delete(l.ember, k)
			}
		}
	}
	nilai, ada := l.ember[kunci]
	if !ada {
		nilai = &ember{token: l.burst, terakhir: sekarang}
		l.ember[kunci] = nilai
	} else if detik := sekarang.Sub(nilai.terakhir).Seconds(); detik > 0 {
		nilai.token = math.Min(l.burst, nilai.token+detik*l.lajuPerDetik)
		nilai.terakhir = sekarang
	}
	if nilai.token < 1 {
		kurang := 1 - nilai.token
		detik := kurang / l.lajuPerDetik
		tunggu := time.Duration(math.Ceil(detik)) * time.Second
		if tunggu < time.Second {
			tunggu = time.Second
		}
		return false, tunggu
	}
	nilai.token--
	return true, 0
}

func (l *rateLimiter) bungkus(next http.HandlerFunc) http.HandlerFunc {
	return l.bungkusDengan(next, ipKlien)
}

func (l *rateLimiter) bungkusGlobal(next http.HandlerFunc) http.HandlerFunc {
	return l.bungkusDengan(next, func(*http.Request) string { return "global" })
}

func (l *rateLimiter) bungkusDengan(
	next http.HandlerFunc, kunci func(*http.Request) string,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ok, tunggu := l.izinkanDenganTunggu(kunci(r), time.Now())
		if !ok {
			detik := int(math.Ceil(tunggu.Seconds()))
			if detik < 1 {
				detik = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(detik))
			w.Header().Set("Cache-Control", "no-store")
			tulisJSON(
				w,
				http.StatusTooManyRequests,
				errorResponse{Error: "terlalu banyak permintaan; coba lagi nanti"},
			)
			return
		}
		next(w, r)
	}
}

// ipKlien mengambil alamat IP klien dari sisi paling kanan X-Forwarded-For.
// Entri paling kiri dapat diisi bebas oleh klien; proxy yang menambahkan
// alamat asli menambahkannya di kanan. Header CF-Connecting-IP sengaja
// diabaikan karena tidak bisa diverifikasi tanpa daftar proxy tepercaya.
func ipKlien(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		bagian := strings.Split(xff, ",")
		for i := len(bagian) - 1; i >= 0; i-- {
			kandidat := strings.TrimSpace(bagian[i])
			if ip := net.ParseIP(kandidat); ip != nil {
				return ip.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	if r.RemoteAddr == "" {
		return "tidak-diketahui"
	}
	return r.RemoteAddr
}
