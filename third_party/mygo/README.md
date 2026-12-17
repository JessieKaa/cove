# Cove's mygo fork

This is a trimmed copy of `github.com/egoist/mygo` **v1.0.0-beta.2**,
licensed under the included `LICENSE`. It contains the mygo packages used by
Cove's Linux, macOS and Windows builds and their required embedded resources;
upstream tests and unrelated packages are omitted.

## Local patch

The Linux backend binds a delayed title-bar drag to the current left-button
press, cancels it on release/cancellation, focus loss, hide/close and window
geometry/state changes, and uses X11 root coordinates for its movement
threshold (surface coordinates with geometry-change cancellation on Wayland).
A 300 ms pending maximize target avoids toggles based on stale window-manager
state. `internal/dragstate` contains the pure-Go gesture logic and tests.
Desktop-specific title-bar double-click preferences are not implemented.

## Updating and upstreaming

When upgrading, compare the new upstream Linux window and surface code with
this fork, regenerate the trimmed package/resource set for all supported
platforms, reapply or drop the patch as appropriate, and run the gesture tests,
Cove builds/tests and manual X11/Wayland interaction checks. Keep the module
replacement until the upstream fix is available in the selected version.

The planned upstream PR should include the press lifecycle and geometry guards,
the pending maximize target and deterministic tests, with X11 WM reproduction
and regression steps. Coordinate with upstream on platform behavior and the
Wayland fallback before removing this fork.
