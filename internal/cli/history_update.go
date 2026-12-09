package cli

import (
	"context"
	"net/http"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/tui"
	"github.com/baaaaaaaka/pi-helper/internal/update/self"
)

func (o *rootOptions) historyUpdateCheck(version string) func(context.Context) tui.UpdateStatus {
	if _, valid := self.NormalizeVersion(version); !valid {
		return nil
	}
	return func(ctx context.Context) tui.UpdateStatus {
		ctx, cancel := context.WithTimeout(ctx, helperReleaseCheckLimit)
		defer cancel()
		status := tui.UpdateStatus{Supported: true}
		err := o.withRoutedHTTP(ctx, func(client *http.Client) error {
			u := daemonUpdater{
				source:    self.ReleaseSource{Client: client, Repo: defaultReleaseRepo},
				installed: version, now: time.Now,
			}
			offer, err := u.Check(ctx, false, true)
			status.UpdateAvailable = offer.Tag != ""
			return err
		})
		if err != nil {
			status.Error = err.Error()
		}
		return status
	}
}
