package provider

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type modelExchange func(source, target string) error

func replaceModels(exchange modelExchange, stage, target, before, after string) error {
	if before == "" {
		if err := os.Link(stage, target); errors.Is(err, os.ErrExist) {
			return ErrStale
		} else {
			return err
		}
	}
	current, err := fileDigest(target)
	if err != nil {
		return err
	}
	if current != before {
		return ErrStale
	}
	candidate := stage + ".swap"
	if err := os.Link(stage, candidate); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		d, err := fileDigest(candidate)
		if err != nil || d != after {
			return errors.Join(errors.New("invalid provider replacement candidate"), err)
		}
	}
	return exchange(candidate, target)
}

func checkDisplaced(stage, target, before, after string) (journalDecision, error) {
	prior := displacedFile(stage + ".swap")
	if second := displacedFile(prior); second != prior {
		d, err := fileDigest(second)
		if err != nil {
			return "", err
		}
		if d != "" && d != after {
			return "", fmt.Errorf("%w: concurrent edits are at %s and %s", ErrStale, target, second)
		}
	}
	displaced, err := fileDigest(prior)
	if err != nil || displaced == "" {
		return "", err
	}
	if displaced == before {
		return publishJournal, syncDirectory(filepath.Dir(target))
	}
	if prior == stage+".swap" && displaced == after {
		// On Unix a crash before the exchange can leave the candidate in place.
		return "", nil
	}
	current, err := fileDigest(target)
	if err != nil {
		return "", err
	}
	if current != after {
		return "", fmt.Errorf("%w: concurrent edits are at %s and %s", ErrStale, target, prior)
	}
	if err := exchangeModels(prior, target); err != nil {
		return "", err
	}
	actual, err := fileDigest(displacedFile(prior))
	if err != nil || actual != after {
		return "", errors.Join(err, fmt.Errorf("%w: concurrent edits are at %s and %s", ErrStale, target, displacedFile(prior)))
	}
	return discardJournal, syncDirectory(filepath.Dir(target))
}

func cleanPublication(stage string) error {
	swap := stage + ".swap"
	prior := displacedFile(swap)
	err := errors.Join(removeStage(stage), removeStage(swap))
	if prior != swap {
		err = errors.Join(err, removeStage(prior), removeStage(displacedFile(prior)))
	}
	return err
}
