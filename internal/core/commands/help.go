package commands

import "github.com/baaaaaaaka/pi-helper/internal/core/catalog"

// ControlHelp selects the usage document for a Control chat.
func ControlHelp(c *catalog.Catalog, arg string) (catalog.RichDoc, error) {
	if IsAdvancedHelpArg(arg) {
		return c.Render(catalog.ControlAdvancedHelp)
	}
	return c.Render(catalog.ControlHelp)
}

// WorkHelp selects the usage document for a Work chat.
func WorkHelp(c *catalog.Catalog, arg string) (catalog.RichDoc, error) {
	if IsAdvancedHelpArg(arg) {
		return c.Render(catalog.WorkAdvancedHelp)
	}
	return c.Render(catalog.WorkHelp)
}
