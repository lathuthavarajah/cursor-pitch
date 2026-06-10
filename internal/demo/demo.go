// Package demo provides scripted providers so the full harness — including
// real sandbox execution — runs end-to-end offline. The script reproduces a
// canonical debate: the Generator reaches for the standard library, the
// Adversary rejects it on the custom-implementation constraint, and the
// revision converges. Designed for the tasks/atoi.json task.
package demo

import "github.com/lathu/agent-debate-harness/internal/llm"

const round1Code = "```go\n" + `package main

import "strconv"

// ParseInt parses a signed decimal integer.
func ParseInt(s string) (int, error) {
	return strconv.Atoi(s)
}

func main() {}
` + "```"

const round1Critique = `{"verdict":"REVISE","violations":[
{"class":"DEPENDENCY","detail":"imports strconv; the task requires a custom low-level implementation with no stdlib parsing","severity":3},
{"class":"LOGIC","detail":"delegating to strconv.Atoi means overflow semantics were never reasoned about","severity":2}]}`

const round2Code = "```go\n" + `package main

import "errors"

var ErrSyntax = errors.New("invalid syntax")
var ErrRange = errors.New("value out of range")

// ParseInt parses a signed decimal integer without the standard library.
func ParseInt(s string) (int, error) {
	if s == "" {
		return 0, ErrSyntax
	}
	neg := false
	i := 0
	if s[0] == '+' || s[0] == '-' {
		neg = s[0] == '-'
		i++
		if i == len(s) {
			return 0, ErrSyntax
		}
	}
	// Accumulate the magnitude in uint so MinInt (magnitude maxInt+1)
	// fits without overflow tricks.
	const maxInt = ^uint(0) >> 1
	cutoff := maxInt // largest legal magnitude
	if neg {
		cutoff = maxInt + 1
	}
	var n uint
	for ; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, ErrSyntax
		}
		d := uint(c - '0')
		if n > (cutoff-d)/10 {
			return 0, ErrRange
		}
		n = n*10 + d
	}
	if neg {
		return int(-n), nil
	}
	return int(n), nil
}

func main() {}
` + "```"

const round2Critique = `{"verdict":"APPROVE","violations":[
{"class":"CONTROL_FLOW","detail":"overflow branch nesting is deeper than necessary","severity":1}]}`

// Providers returns scripted (generator, adversary) providers.
// Each agent gets its own script so call ordering stays independent.
func Providers() (llm.Provider, llm.Provider) {
	gen := &llm.Scripted{Responses: []string{round1Code, round2Code}}
	adv := &llm.Scripted{Responses: []string{round1Critique, round2Critique}}
	return gen, adv
}
