// Package backup writes a data directory's catalog and every original it
// references into one uncompressed tar, and restores such a tar into an empty
// directory. Its output, logs, and reports never hold mail content, message
// addresses, names, or file names.
package backup
