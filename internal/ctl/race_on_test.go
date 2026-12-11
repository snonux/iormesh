//go:build race

package ctl

// raceEnabled says the test binary was built with -race. The tests that
// encrypt or decrypt a secret key skip then (skipScryptUnderRace):
// minisign's scrypt runs at libsodium's sensitive limits, one 1 GiB
// buffer per call, and under the race detector's shadow memory the sign
// and keygen tests alone peaked at 6.4 GiB (task yw4, measured
// 2026-12-11), past the 6G the gates run under. internal/release does
// the same (task ww4). race_off_test.go is the other half.
const raceEnabled = true
