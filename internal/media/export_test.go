//go:build darwin || linux

package media

// External-package HTTP integration tests use the production queue with the
// same fake local renderer as the queue unit tests. No test hook ships.
var NewFixtureManager = mockManager
