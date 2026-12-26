To add a new query, you would have to:

1. In `configuration/configuration.go` add a new var for the new flag. If the flag isn't a boolean, add also a varSet. Add them below `// flag variables`.
2. If not boolean, add the detection switch at `func setVisitedFlags(f *flag.Flag)`.
3. Register the flag inside `func setParseFlags()`.
4. Inside `func setOpAndQParams()` add your new query detection (`// Determine operation`). If your query takes a string, let it be the query string. If it takes an int, assign it to `QParams.Kappa`. If you need both, add a new field to `QueryParams` in `configuration/exported.go`.
5. Add the constant for its operation (`QUERY_[OPERATION]`) in `configuration/exported.go` under `// Available query types`.
6. Inside `database/queries.go` add a method of type `func (d Database) Name(out result.Writer, qp conf.QueryParams) error` that implements your query. Write the result to `out` while you read it, so that it does not have to fit in memory. It should not end with a newline.
7. Inside `func (d Database) WriteQuery` add a case for your query type.
8. In `configuration/exported.go` add help text for your query (`func PrintHelp`).
