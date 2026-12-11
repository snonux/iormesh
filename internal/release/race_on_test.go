//go:build race

package release

// raceEnabled says the test binary was built with -race. The tests that
// encrypt or decrypt a secret key skip then (skipScryptUnderRace):
// minisign's scrypt runs at libsodium's sensitive limits, N=2^20 and r=8,
// one 1 GiB buffer per call, and the race detector's shadow of that
// buffer takes a single call to 6.2 GiB resident and the package to
// 8.4 GiB (task ww4, measured 2026-12-11), past the 6G the gates run
// under. race_off_test.go is the other half.
const raceEnabled = true
