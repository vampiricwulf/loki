package main

// serverFeatures is reported by GET /health. The desktop viewer is updated
// separately from the server, and a job query condition an older server doesn't
// know selects the whole library, so the viewer asks before using a new one.
//
//   - line-search: POST /api/media/query mode "LINE", and line:"..." in job
//     queries.
//   - indexed-search: POST /api/media/query with "library" answers from the
//     search index, or with 409.
var serverFeatures = []string{"line-search", "indexed-search"}
