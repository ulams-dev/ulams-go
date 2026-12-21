// Package contracts holds the interfaces and the small data structs the
// ported packages use to call each other.
//
// Go forbids import cycles, and the PHP application's 30 packages depend on
// each other in a cycle, so a ported package never imports another ported
// package: it declares what it needs here, and the providing package
// registers its implementation while the application builds.
//
// A package provides its implementation in its Register method:
//
//	func (p *Package) Register(app *laravel.Registrar) error {
//		contracts.Provide[contracts.Users](app, usersService{})
//
//		return nil
//	}
//
// A package that needs it reads it back from the context it is given:
//
//	users, err := contracts.Use[contracts.Users](ctx)
//	if err != nil {
//		return err
//	}
//
// Use never panics: when no installed package provided the interface it
// answers a *MissingError naming the interface.
//
// The rules — what may go in this package, what a ported package may import
// and how to add an interface — live in port/CONTRACTS.md; read it first.
package contracts

import "context"

// UserRef is the small user reference shared between ported packages: the
// fields one package needs from a user without importing the users package
// or its model. The PHP users table carries first_name and last_name
// (Ulams\Core\Models\User), so the fields mirror those columns.
type UserRef struct {
	ID        int64
	Email     string
	FirstName string
	LastName  string
}

// Users is the interface the users package provides and every other ported
// package calls. Interfaces here are named after their providing package and
// carry only the methods a caller really needs.
type Users interface {
	// Find returns the user with the given id. It answers an error when no
	// user carries the id; the providing package decides which error.
	Find(ctx context.Context, id int64) (UserRef, error)
}

// Courses is the interface the courses package provides and every other
// ported package calls. The courses package is not ported yet; the courses
// task provides the implementation.
type Courses interface {
	// PublishedIDs returns the ids of the courses whose status is published
	// (the PHP CourseStatusEnum::PUBLISHED, "published"). It answers an
	// empty slice when no course is published.
	PublishedIDs(ctx context.Context) ([]int64, error)
}

// Tags is the interface the tags package provides and the courses package
// calls: the courses package's GET /api/tags/uniqueTags endpoint (task
// 102900) answers the distinct titles of the tags of the published courses.
type Tags interface {
	// UniqueTagsFromActiveCourses returns the distinct titles of the tags
	// attached to published courses.
	UniqueTagsFromActiveCourses(ctx context.Context) ([]string, error)
}
