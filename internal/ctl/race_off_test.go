//go:build !race

package ctl

// raceEnabled is false without -race, so the sign and keygen tests run
// in every ordinary `mage test`; race_on_test.go explains their skip
// under -race.
const raceEnabled = false
