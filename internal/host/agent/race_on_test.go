//go:build race

package agent_test

// raceDetector is true in a build with -race, to skip tests with a known race until it is fixed.
const raceDetector = true
