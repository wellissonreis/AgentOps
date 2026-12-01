// Package alerts evaluates deterministic, configurable rules over stored
// events. Every alert carries its evidence, denominator and limit; a rule
// without enough data says so instead of reporting zero.
//
// It depends on ctxdiag, which reads the database: nothing of it is built for js.
package alerts
