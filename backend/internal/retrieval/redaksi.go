package retrieval

import (
	"errors"
	"net/url"
	"strings"
)

// RedaksiURL membuang query string, fragmen, dan kredensial dari URL sebelum
// URL itu dicatat di log atau dibungkus ke error. URL server model memuat
// MODEL_API_KEY di query string, jadi URL utuh tidak boleh muncul di log.
func RedaksiURL(raw string) string {
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return redaksiSederhana(raw)
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	return parsed.String()
}

func redaksiSederhana(raw string) string {
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		return raw[:i]
	}
	return raw
}

// redaksiErrorURL menyalin *url.Error dengan URL yang sudah disunting supaya
// pesan error bawaan net/http tidak ikut membocorkan query string rahasia.
func redaksiErrorURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		salinan := *urlErr
		salinan.URL = RedaksiURL(urlErr.URL)
		return &salinan
	}
	return err
}
