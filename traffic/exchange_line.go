package traffic

// Fork addition: the recorded method and full URL of one exchange, for "copy as curl" (the raw
// request text has no scheme).

// Line returns the method and URL recorded for an exchange.
func (t *Traffic) Line(id string) (method, url string, err error) {
	err = t.db.QueryRow(`SELECT COALESCE(method,''), COALESCE(url,'') FROM exchanges WHERE id=?`, id).Scan(&method, &url)
	return method, url, err
}
