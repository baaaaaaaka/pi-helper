package engine

import "github.com/baaaaaaaka/pi-helper/internal/core/catalog"

var engineCatalog = loadCatalog()

func loadCatalog() *catalog.Catalog {
	c, err := catalog.New()
	if err != nil {
		panic(err)
	}
	return c
}

func catalogText(id catalog.ID, args ...any) string {
	text, err := engineCatalog.Format(id, args...)
	if err != nil {
		panic(err)
	}
	return text
}
