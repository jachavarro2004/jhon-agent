package ldd

import (
	"errors"
	"slices"
	"sync"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/contract"
)

// This file is `jhon status [change] [--json | --brief]`.
//
// It reports what a change directory holds: each artifact's state, task
// progress, the last recorded test run, the verification, notes, and one
// advisory `next` suggestion. It is informational: it never refuses or
// blocks a phase, and phases may be skipped freely. It is a reading of files
// and nothing more: the same tree always gives the same answer.
//
// Values (artifact states, next actions, the passing verdict) come from
// contracts/vocabulary.yaml by position, never spelled here, read on first
// use.

type statusVocabulary struct {
	missing, partial, done, pass string
	// routed are the phases status may suggest, those that are also
	// actions: propose, spec, design, tasks, apply, verify, archive.
	routed                    []string
	selectChange, startChange string
	invalidEvidence           string
}

var statusVocab = sync.OnceValues(func() (statusVocabulary, error) {
	states, err := contract.Vocabulary("artifact_state", 3)
	if err != nil {
		return statusVocabulary{}, err
	}
	verdicts, err := contract.Vocabulary("envelope_verdict", 2)
	if err != nil {
		return statusVocabulary{}, err
	}
	src, err := contract.Contract("vocabulary.yaml")
	if err != nil {
		return statusVocabulary{}, err
	}
	phases, actions := contract.List(src, "phases"), contract.List(src, "next_action")
	var routed, other []string
	for _, p := range phases {
		if slices.Contains(actions, p) {
			routed = append(routed, p)
		}
	}
	for _, a := range actions {
		if !slices.Contains(phases, a) {
			other = append(other, a)
		}
	}
	if len(other) != 2 {
		return statusVocabulary{}, errors.New("contracts/vocabulary.yaml: next_action must hold exactly two non-phase actions")
	}
	if len(routed) != 7 {
		return statusVocabulary{}, errors.New("contracts/vocabulary.yaml: expected seven routed phases, propose through archive")
	}
	evidence, err := contract.Vocabulary("strict_tdd_evidence_state", 3)
	if err != nil {
		return statusVocabulary{}, err
	}
	return statusVocabulary{states[0], states[1], states[2], verdicts[0], routed, other[0], other[1], evidence[1]}, nil
})

// StatusVocabulary reads the values status needs, so a command fails up
// front when they are broken, before it reads its arguments.
func StatusVocabulary() error {
	_, err := statusVocab()
	return err
}

// sv is the vocabulary; a caller that has not checked StatusVocabulary
// panics on a broken one.
func sv() statusVocabulary {
	v, err := statusVocab()
	if err != nil {
		panic(err)
	}
	return v
}
