package llm

import "strings"

const (
	awalanSitasi   = "[[pasal:"
	penutupSitasi  = "]]"
	batasPanjangID = 64
)

// FormatSitasi membentuk penanda sitasi kanonik untuk satu pasal_id.
func FormatSitasi(pasalID string) string {
	return awalanSitasi + pasalID + penutupSitasi
}

// SaringanSitasi mem-parse penanda [[pasal:<id>]] dari aliran teks LLM.
//
// Hanya pasal_id yang ada di himpunan diizinkan yang diteruskan ke keluaran.
// Penanda dengan id di luar konteks dibuang dan dilaporkan lewat laporTidakSah.
// Saringan menahan potongan penanda yang belum lengkap supaya penanda yang
// terbelah antar-chunk tetap dikenali. Penanda yang ditulis LLM dengan tanda
// penutup rusak tetap diselamatkan id-nya selama id itu ada di konteks.
type SaringanSitasi struct {
	diizinkan     map[string]struct{}
	laporTidakSah func(pasalID string)
	buf           string
	sitasi        []string
	terlihat      map[string]struct{}
}

// NewSaringanSitasi membuat saringan untuk himpunan pasal_id konteks.
func NewSaringanSitasi(diizinkan []string, laporTidakSah func(pasalID string)) *SaringanSitasi {
	himpunan := make(map[string]struct{}, len(diizinkan))
	for _, id := range diizinkan {
		himpunan[id] = struct{}{}
	}
	return &SaringanSitasi{
		diizinkan:     himpunan,
		laporTidakSah: laporTidakSah,
		sitasi:        []string{},
		terlihat:      make(map[string]struct{}),
	}
}

// Tulis memproses satu potongan teks dan mengembalikan bagian yang aman
// dikirim ke klien.
func (s *SaringanSitasi) Tulis(potongan string) string {
	if potongan == "" {
		return ""
	}
	s.buf += potongan

	var keluaran strings.Builder
	for {
		idx := strings.Index(s.buf, "[[")
		if idx < 0 {
			if strings.HasSuffix(s.buf, "[") {
				keluaran.WriteString(s.buf[:len(s.buf)-1])
				s.buf = "["
			} else {
				keluaran.WriteString(s.buf)
				s.buf = ""
			}
			break
		}
		if idx > 0 {
			keluaran.WriteString(s.buf[:idx])
			s.buf = s.buf[idx:]
		}

		if strings.HasPrefix(s.buf, awalanSitasi) {
			if !s.prosesPenanda(&keluaran) {
				break
			}
			continue
		}

		// Bisa jadi penanda sitasi yang belum lengkap, misalnya "[[pa".
		if len(s.buf) < len(awalanSitasi) && strings.HasPrefix(awalanSitasi, s.buf) {
			break
		}

		// Bukan penanda sitasi; pertahankan "[" sebagai teks biasa lalu lanjut.
		keluaran.WriteByte('[')
		s.buf = s.buf[1:]
	}
	return keluaran.String()
}

// prosesPenanda memproses buffer yang diawali awalanSitasi. Mengembalikan
// false bila penanda belum lengkap dan harus menunggu potongan berikutnya.
func (s *SaringanSitasi) prosesPenanda(keluaran *strings.Builder) bool {
	setelah := s.buf[len(awalanSitasi):]
	akhir := 0
	for akhir < len(setelah) && isIDChar(setelah[akhir]) {
		akhir++
	}
	if akhir == len(setelah) {
		// Id bisa saja terpotong di batas chunk. Tunggu sampai karakter
		// berikutnya atau penutup datang.
		return false
	}

	mentah := setelah[:akhir]
	sisa := setelah[akhir:]
	if strings.HasPrefix(sisa, penutupSitasi) {
		s.buf = sisa[len(penutupSitasi):]
		s.proses(mentah, keluaran)
		return true
	}
	if sisa == "]" {
		// Bisa jadi karakter pertama dari penutup "]]" yang terbelah antar-chunk.
		return false
	}

	// Penanda rusak: id valid tetapi tidak langsung diikuti "]]". Selamatkan
	// id bila ada di konteks, lalu biarkan sisa teks diproses biasa. Satu "]"
	// yatim ikut dibuang karena jelas bagian dari penanda yang rusak.
	potong := akhir
	if strings.HasPrefix(sisa, "]") {
		potong++
	}
	if akhir > 0 {
		id := strings.ToLower(mentah)
		if _, ok := s.diizinkan[id]; ok {
			s.terima(id, keluaran)
			s.buf = setelah[potong:]
			return true
		}
		if s.laporTidakSah != nil {
			s.laporTidakSah(mentah)
		}
		s.buf = setelah[potong:]
		return true
	}

	// "[[pasal:" diikuti karakter non-id yang bukan penutup; buang awalannya.
	if s.laporTidakSah != nil {
		s.laporTidakSah(mentah)
	}
	s.buf = setelah[akhir:]
	return true
}

// Selesai mengosongkan sisa buffer di akhir aliran. Penanda yang terpotong
// tanpa penutup dibuang sebagai sitasi tidak sah.
func (s *SaringanSitasi) Selesai() string {
	if s.buf == "" {
		return ""
	}
	sisa := s.buf
	s.buf = ""
	if strings.HasPrefix(sisa, awalanSitasi) {
		id := sisa[len(awalanSitasi):]
		if len(id) > batasPanjangID {
			id = id[:batasPanjangID]
		}
		if s.laporTidakSah != nil {
			s.laporTidakSah(id)
		}
		return ""
	}
	return sisa
}

// Sitasi mengembalikan pasal_id sah yang muncul, unik, sesuai urutan kemunculan.
func (s *SaringanSitasi) Sitasi() []string {
	hasil := make([]string, len(s.sitasi))
	copy(hasil, s.sitasi)
	return hasil
}

func (s *SaringanSitasi) proses(id string, keluaran *strings.Builder) {
	id = strings.ToLower(id)
	if _, ok := s.diizinkan[id]; !ok {
		if s.laporTidakSah != nil {
			s.laporTidakSah(id)
		}
		return
	}
	s.terima(id, keluaran)
}

func (s *SaringanSitasi) terima(id string, keluaran *strings.Builder) {
	keluaran.WriteString(awalanSitasi)
	keluaran.WriteString(id)
	keluaran.WriteString(penutupSitasi)
	if _, sudah := s.terlihat[id]; !sudah {
		s.terlihat[id] = struct{}{}
		s.sitasi = append(s.sitasi, id)
	}
}

func isIDChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-'
}
