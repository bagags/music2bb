# Classical catalogue references

Classical matching recognizes work references such as `BWV 1007`,
`Hob. XVI:52`, and `Wq 182/3`. Parsing is provided by the dependency-free
[`classical-catalogue-id-parser`](https://github.com/bagags/classical-catalogue-id-parser)
Go module; music2bb does not maintain a separate symbol registry or grammar.

Version 0.2.0 of the external module embeds a revision-2 registry with 170
canonical symbols and 9 explicit aliases. Aliases are normalized to their
canonical symbol, so equivalent spellings such as `K 626` and `KV 626` compare
as the same reference. Its
[`REGISTRY.md`](https://github.com/bagags/classical-catalogue-id-parser/blob/main/REGISTRY.md)
documents the full source provenance, version policy, strict identifier
grammar, and normalization rules.

## Matcher behavior

Only the `classical` mode consults the catalogue parser. A shared reference
sets the candidate's title component to 100 before the five configured
weights are applied unless the source and candidate explicitly name different
movements. A conflicting single-movement candidate remains visible but is
capped below the automatic title threshold. A different reference does not
reduce or otherwise change the ordinary similarity score. The `standard`
mode, query phases, custom weights, total thresholds, and ambiguity rules are
unchanged. Keyword profiles are independent of this catalogue behavior.

## Parser compatibility

Music2bb uses the parser's stable `SharedReference` API. Version 0.2.0 expands
catalogue coverage and canonicalizes aliases, but the matcher's scoring rules
are unchanged: any shared normalized reference receives the title boost.
