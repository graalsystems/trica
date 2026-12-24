# ADR-0077: The application map

- **Status**: accepted (2026-12)
- **Concerns**: `internal/appmap`, `GET /api/v1/applications/map`, `internal/graph` (an edge keeps its source)
- **Builds on**: [ADR 0071](0071-application-catalog.md), [ADR 0075](0075-evidence-links-between-applications.md)

## Context

The links between applications are held at the level they were found: a catalogue declares them
between applications, a collector sees them between instances, workloads and endpoints. Reading
them one object at a time does not say which applications use which, nor which declarations the
platform confirms. Grouping them in the client would need every object and relation of the
inventory, and would leave the rights to each client.

## Decision

1. **One computation on the server**, `internal/appmap`, from the cached graph: applications as
   nodes, one link per ordered pair of applications, one route.
2. **Which relations.** `depends_on` and `calls` (declared links: they move impact) and
   `relies_on` (evidence: it moves none).
3. **Resolution of an end.** An application is itself; a component and an instance go up their
   parents; a workload is what the instances that run on it are; an endpoint is what it exposes.
   An end may be several applications (a shared workload). Links inside one application are
   dropped. A relation with an end in no application is only counted.
4. **One link, both natures.** It says whether it is `declared` and what `evidence` it has, so
   the review asks two questions: evidence without declaration (`filter=undeclared`) and
   declaration without evidence (`filter=unevidenced`). The evidence counts come from the
   current rows: when several sources claim a pair, the winning claim's evidence shows, not the
   union (ADR 0075).
5. **Rights are applied to everything.** A relation counts only for a caller who reads both its
   ends and every object the roll-up goes through. Instances, health, link counts, the
   unresolved count and the filters are computed from that. The owner is the `owned_by` teams
   and people the caller may read, else the `owner` attribute, for a caller who may read teams
   (people, for an address). The test is that the map equals the one of an inventory holding
   only what the caller reads. An application that is not readable is answered as one that does
   not exist.

## Consequences

- The route's first gate is the product's: a role restricted to some types or sites is refused
  there with 403, so the rules of point 5 protect what an authorizer lets through.
- For a partial reader, "no evidence" or "no declaration" means none that this reader sees.
- The answer is whole, not paged: it grows with the number of applications and links.
- A new relation type between applications is not on the map until it is added here.
