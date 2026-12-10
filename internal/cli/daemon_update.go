package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/update/self"
)

const helperReleaseCheckLimit = 8 * time.Second

type daemonUpdater struct {
	source    self.ReleaseSource
	installed string
	now       func() time.Time
	install   func(context.Context, self.AutoUpdateCandidate) error
}

func (o *rootOptions) daemonUpdater(r *cliRuntime, version string, now func() time.Time) daemonUpdater {
	source := self.ReleaseSource{Client: &http.Client{Transport: r.transport}, Repo: defaultReleaseRepo}
	return o.releaseUpdater(source, version, now)
}

func (o *rootOptions) releaseUpdater(source self.ReleaseSource, version string, now func() time.Time) daemonUpdater {
	return daemonUpdater{source: source, installed: version, now: now,
		install: func(ctx context.Context, candidate self.AutoUpdateCandidate) error {
			_, err := o.prepareRelease(ctx, source, candidate, self.Store.InstallNewer)
			return err
		}}
}

func (u daemonUpdater) Check(ctx context.Context, prerelease, manual bool) (engine.UpdateOffer, error) {
	mode := self.AutomaticStable
	if prerelease {
		mode = self.AutomaticPrerelease
	}
	if manual {
		mode = self.ManualStable
		if prerelease {
			mode = self.ManualPrerelease
		}
	}
	installed, valid := self.NormalizeVersion(u.installed)
	if !valid {
		if !manual {
			return engine.UpdateOffer{}, nil
		}
		installed = "0.0.0"
	}
	releases, err := u.checkReleases(ctx)
	if err != nil {
		return engine.UpdateOffer{}, err
	}
	candidate := self.SelectAutoUpdateCandidate(releases, self.AutoUpdateSelectionOptions{
		InstalledVersion: installed, Now: u.now(), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Mode: mode,
	}).Candidate
	if candidate == nil {
		return engine.UpdateOffer{}, nil
	}
	return engine.UpdateOffer{Tag: candidate.TagName}, nil
}

func (u daemonUpdater) checkReleases(ctx context.Context) ([]self.GitHubRelease, error) {
	index, cancel := context.WithTimeout(ctx, helperReleaseCheckLimit)
	defer cancel()
	releases, indexErr := u.source.Index(index, "")
	if indexErr == nil {
		return releases, nil
	}
	releases, err := u.releases(ctx)
	if err != nil {
		return nil, errors.Join(indexErr, err)
	}
	return releases, nil
}

func (u daemonUpdater) releases(ctx context.Context) ([]self.GitHubRelease, error) {
	ctx, cancel := context.WithTimeout(ctx, helperReleaseCheckLimit)
	defer cancel()
	return u.source.List(ctx)
}

func (u daemonUpdater) Install(ctx context.Context, offer engine.UpdateOffer) error {
	if offer.Tag == "" {
		return errors.New("helper update offer has no tag")
	}
	ctx, cancel := context.WithTimeout(ctx, updateLimit)
	defer cancel()
	// The static index first: the GitHub API allows few unauthenticated requests per
	// address, and a shared office address exhausts them (403 rate limit).
	releases, err := u.checkReleases(ctx)
	if err != nil {
		return err
	}
	candidate, err := (upgradeOptions{version: offer.Tag}).selectRelease(releases, u.installed, u.now())
	if err != nil {
		// The index lists only recent releases; an older requested tag needs the API.
		if releases, err = u.releases(ctx); err != nil {
			return err
		}
		if candidate, err = (upgradeOptions{version: offer.Tag}).selectRelease(releases, u.installed, u.now()); err != nil {
			return fmt.Errorf("resolve requested helper release: %w", err)
		}
	}
	return u.install(ctx, *candidate)
}
