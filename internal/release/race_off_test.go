//go:build !race

package release

// raceEnabled is false without -race, so the secret key tests run in
// every ordinary `mage test`; race_on_test.go explains their skip under
// -race.
const raceEnabled = false
