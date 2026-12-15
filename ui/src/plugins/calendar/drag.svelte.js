// What's being dragged on the calendar (a piece of work, and the team
// row it came from), since a drop target can't read the drag's data until
// it's dropped.
export const drag = $state({ item: null });
