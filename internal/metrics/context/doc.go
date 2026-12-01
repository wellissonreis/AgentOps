// Package ctxdiag diagnoses observable context: AI-Memory calls, repeated file
// reads, exact duplicates, compactions and source coverage. Sizes are bytes,
// never tokens, and a repetition is not proof of waste.
//
// It reads the database, so nothing of it is built for js.
package ctxdiag
