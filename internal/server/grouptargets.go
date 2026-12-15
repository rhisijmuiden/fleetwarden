package server

import "slices"

// groupsOverlap reports whether a target list of groups reaches a device that
// is a member of the given groups (its static group plus its dynamic groups).
func groupsOverlap(targets, member []int64) bool {
	return slices.ContainsFunc(targets, func(g int64) bool { return slices.Contains(member, g) })
}

// deviceGroups is the static group plus the dynamic memberships of a device.
// The static group is added in case group_ids was not filled in.
func deviceGroups(static int64, groupIDs []int64) []int64 {
	if slices.Contains(groupIDs, static) {
		return groupIDs
	}
	return append(slices.Clip(groupIDs), static)
}
