// Package archtest holds IAM's architecture tests only. It imports no IAM
// package, so its tests parse the source and still run when a forbidden
// import would also be an import cycle.
package archtest
