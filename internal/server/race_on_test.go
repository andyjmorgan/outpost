//go:build race

package server

// raceDetector is true in a build with -race, to skip tests with a known race until it is fixed.
const raceDetector = true
