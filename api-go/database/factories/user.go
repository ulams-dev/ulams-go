package factories

import (
	"go.laravel.com/factory"

	"app/models"
)

var User = factory.New(func(fake *factory.Faker) models.User {
	// Email is a pointer: the PHP users table declares it nullable.
	email := fake.Unique().Email()

	return models.User{
		Name:            fake.Name(),
		Email:           &email,
		EmailVerifiedAt: new(fake.Now()),
		Password:        fake.Password(),
	}
})

func Unverified(_ *factory.Faker, user *models.User) {
	user.EmailVerifiedAt = nil
}
