package files

import (
	"context"
	"strconv"

	laravel "go.laravel.com"

	"app/auth"
)

// This file ports the files package's event listeners
// (api/packages/files/src/Providers/EventServiceProvider.php): seven
// synchronous closure listeners that add or remove an
// access_to_directories entry on a user. Each closure calls
// addUserAccessToDirectory or removeUserAccessToDirectory with a directory
// path built from the DirectoryNamesEnum constant and the entity's key;
// the Go port builds the same path from the DirectoryNames constants and
// the entity's id.
//
// The durable/in-process classification (port/LARAVEL-GO-NOTES.md §7,
// recorded in port/packages/files/deviations.md): all seven are
// in-process — synchronous closure listeners in PHP, a fast database
// update, no tries/backoff. They register with laravel.ListenAtDispatch,
// the counterpart of the PHP synchronous Event::listen closure: the write
// takes part in the dispatching transaction instead of waiting for the
// commit; there is no queue.
//
// Only the AccountConfirmed listener registers today: its event lives in
// api-go/auth (the files → app/auth import exception in port/CONTRACTS.md).
// The six listeners whose events belong to the courses, webinar and
// stationary-events packages cannot register until those packages land;
// the commented stubs below name each event and the directory path its
// PHP closure builds, and port/packages/files/deviations.md records them
// under "Not yet ported".

// filesListeners is the package's listener list; Package.Register installs
// it with app.Listeners. The declaration lives in package.go, the way the
// auth package's authListeners does.
func init() {
	filesListeners = []laravel.Listener{
		// The AccountConfirmed listener: a user whose account turns
		// confirmed gains access to their avatars directory,
		// avatars/<userId>. It registers with laravel.ListenAtDispatch,
		// the counterpart of the PHP synchronous Event::listen closure:
		// the access_to_directories write takes part in the dispatching
		// transaction, so a create that dispatches AccountConfirmed and
		// then answers the resource (the SCIM user create) answers the
		// state the listener produced, the PHP behaviour. A plain
		// laravel.Listen would defer the write to after the commit, and
		// the answer would carry a stale user.updated_at.
		laravel.ListenAtDispatch(AddAvatarDirectoryOnAccountConfirmed),

		// --- the six listeners whose events are not ported yet -----------
		//
		// Each stub registers as soon as its event type lands with its
		// package; the comment names the PHP event, the listener to add
		// and the directory path the PHP closure builds. The tests for
		// the six land with the courses, webinar and stationary-events
		// packages (port/packages/files/deviations.md).

		// Ulams\Courses\Events\CourseTutorAssigned (courses package):
		// laravel.ListenAtDispatch(AddCourseDirectoryOnCourseTutorAssigned)
		// — AddUserAccessToDirectory(user, "course/<courseId>").

		// Ulams\Courses\Events\CourseTutorUnassigned (courses package):
		// laravel.ListenAtDispatch(RemoveCourseDirectoryOnCourseTutorUnassigned)
		// — RemoveUserAccessToDirectory(user, "course/<courseId>").

		// Ulams\Webinar\Events\WebinarTrainerAssigned (webinar package):
		// laravel.ListenAtDispatch(AddWebinarDirectoryOnWebinarTrainerAssigned)
		// — AddUserAccessToDirectory(user, "webinar/<webinarId>").

		// Ulams\Webinar\Events\WebinarTrainerUnassigned (webinar package):
		// laravel.ListenAtDispatch(RemoveWebinarDirectoryOnWebinarTrainerUnassigned)
		// — RemoveUserAccessToDirectory(user, "webinar/<webinarId>").

		// Ulams\StationaryEvents\Events\StationaryEventAuthorAssigned
		// (stationary-events package):
		// laravel.ListenAtDispatch(AddStationaryEventDirectoryOnAuthorAssigned)
		// — AddUserAccessToDirectory(user, "stationary-events/<id>").

		// Ulams\StationaryEvents\Events\StationaryEventAuthorUnassigned
		// (stationary-events package):
		// laravel.ListenAtDispatch(RemoveStationaryEventDirectoryOnAuthorUnassigned)
		// — RemoveUserAccessToDirectory(user, "stationary-events/<id>").
	}
}

// AddAvatarDirectoryOnAccountConfirmed is the Go port of the
// EventServiceProvider's AccountConfirmed closure listener
// (api/packages/files/src/Providers/EventServiceProvider.php): a user
// whose account turns confirmed gains access to their avatars directory,
// avatars/<userId> — the PHP closure calls
// addUserAccessToDirectory($event->user, DirectoryNamesEnum::AVATARS .
// DIRECTORY_SEPARATOR . $event->user->getKey()).
func AddAvatarDirectoryOnAccountConfirmed(ctx context.Context, e auth.AccountConfirmed) error {
	_, err := AddUserAccessToDirectory(ctx, &e.User,
		DirectoryNames.Avatars+"/"+strconv.FormatInt(e.User.ID, 10))

	return err
}
