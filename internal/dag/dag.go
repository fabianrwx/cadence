// Package dag provides pure, deterministic dependency-graph algorithms for
// issue planning: cycle prevention, longest-path topological layering, and
// bottleneck impact counts.
package dag

import (
	"errors"

	"github.com/google/uuid"
)

var (
	ErrSelfDependency     = errors.New("dag: an issue cannot depend on itself")
	ErrCircularDependency = errors.New("dag: circular dependency detected")
)

// Edge represents a prerequisite -> dependent relationship:
// DependentID is blocked by PrereqID.
type Edge struct {
	PrereqID    uuid.UUID `json:"prereq_id"`
	DependentID uuid.UUID `json:"dependent_id"`
}

// Position is a node's grid cell in a left-to-right layered graph.
type Position struct {
	Column int `json:"column"`
	Row    int `json:"row"`
}

// ValidateNoCycle verifies that adding (issueID depends on prereqID) will not
// introduce a cycle given existing edges.
func ValidateNoCycle(issueID, prereqID uuid.UUID, existing []Edge) error {
	if issueID == prereqID {
		return ErrSelfDependency
	}

	// Build upstream adjacency: dependent -> []prereq.
	prereqs := make(map[uuid.UUID][]uuid.UUID)
	for _, e := range existing {
		prereqs[e.DependentID] = append(prereqs[e.DependentID], e.PrereqID)
	}

	// BFS upstream from prereqID; reaching issueID proves a cycle.
	visited := map[uuid.UUID]bool{prereqID: true}
	queue := []uuid.UUID{prereqID}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if curr == issueID {
			return ErrCircularDependency
		}
		for _, p := range prereqs[curr] {
			if !visited[p] {
				visited[p] = true
				queue = append(queue, p)
			}
		}
	}
	return nil
}

// Layout assigns each node in nodeIDs a (Column, Row) cell via Kahn's
// longest-path algorithm so every prerequisite renders strictly to the left
// of its dependents. Pass nodeIDs pre-sorted for deterministic rows.
func Layout(nodeIDs []uuid.UUID, edges []Edge) map[uuid.UUID]Position {
	dependents := make(map[uuid.UUID][]uuid.UUID, len(nodeIDs))
	inDegree := make(map[uuid.UUID]int, len(nodeIDs))
	column := make(map[uuid.UUID]int, len(nodeIDs))
	known := make(map[uuid.UUID]bool, len(nodeIDs))

	for _, id := range nodeIDs {
		known[id] = true
		inDegree[id] = 0
	}
	for _, e := range edges {
		if !known[e.PrereqID] || !known[e.DependentID] {
			continue
		}
		dependents[e.PrereqID] = append(dependents[e.PrereqID], e.DependentID)
		inDegree[e.DependentID]++
	}

	queue := make([]uuid.UUID, 0, len(nodeIDs))
	for _, id := range nodeIDs {
		if inDegree[id] == 0 {
			queue = append(queue, id)
		}
	}

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, dep := range dependents[curr] {
			if column[curr]+1 > column[dep] {
				column[dep] = column[curr] + 1
			}
			inDegree[dep]--
			if inDegree[dep] == 0 {
				queue = append(queue, dep)
			}
		}
	}

	rowInCol := make(map[int]int)
	positions := make(map[uuid.UUID]Position, len(nodeIDs))
	for _, id := range nodeIDs {
		col := column[id]
		positions[id] = Position{Column: col, Row: rowInCol[col]}
		rowInCol[col]++
	}
	return positions
}

// DownstreamCounts computes how many distinct transitive dependents each node
// unblocks (useful for highlighting critical-path bottlenecks in Epics).
func DownstreamCounts(nodeIDs []uuid.UUID, edges []Edge) map[uuid.UUID]int {
	adj := make(map[uuid.UUID][]uuid.UUID, len(nodeIDs))
	known := make(map[uuid.UUID]bool, len(nodeIDs))
	for _, id := range nodeIDs {
		known[id] = true
	}
	for _, e := range edges {
		if known[e.PrereqID] && known[e.DependentID] {
			adj[e.PrereqID] = append(adj[e.PrereqID], e.DependentID)
		}
	}

	counts := make(map[uuid.UUID]int, len(nodeIDs))
	for _, id := range nodeIDs {
		visited := make(map[uuid.UUID]bool)
		queue := append([]uuid.UUID(nil), adj[id]...)
		for len(queue) > 0 {
			curr := queue[0]
			queue = queue[1:]
			if visited[curr] || curr == id {
				continue
			}
			visited[curr] = true
			queue = append(queue, adj[curr]...)
		}
		counts[id] = len(visited)
	}
	return counts
}
