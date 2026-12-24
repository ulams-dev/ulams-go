package auth

import (
	"context"
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"

	"app/core"
	"app/permissions"
)

// This file ports Ulams\Auth\Exports\UsersExport
// (api/packages/auth/src/Exports/UsersExport.php), the Maatwebsite Excel
// export of users: the headings and the per-user rows the courses package's
// CSV export area (the csv-users package, route api/admin/csv/*) downloads.
// The PHP export implements FromCollection and WithHeadings; the Go port
// answers the same headings and rows and writes the workbook with
// github.com/xuri/excelize/v2 (the maatwebsite/excel counterpart, recorded
// in port/DEPENDENCIES.md). See port/packages/auth/deviations.md.

// UsersExport is the Go port of Ulams\Auth\Exports\UsersExport: the users
// collection the export renders.
type UsersExport struct {
	// Users is the collection the PHP export's constructor takes.
	Users []User
}

// userExportHeadings are the export's column headings, the PHP
// headings() list.
var userExportHeadings = []string{
	"Sl.no",
	"First Name",
	"Last Name",
	"Age",
	"Gender",
	"Country",
	"City",
	"Street",
	"Postcode",
	"Email ID",
	"Roles",
	"Status",
	"Onboarding",
	"Created at",
	"Updated at",
}

// Headings answers the export's column headings, the PHP headings().
func (e UsersExport) Headings() []string {
	return userExportHeadings
}

// Rows builds the export's data rows, the PHP collection(): one row per
// user with the id, the names, the age, the gender name, the address, the
// email, the roles, the status, the onboarding state and the timestamps.
// The roles follow the PHP getRoles: the UserRole members in declaration
// order, each the user holds, capitalized and comma-joined.
func (e UsersExport) Rows(ctx context.Context) ([][]any, error) {
	rows := make([][]any, 0, len(e.Users))

	for _, user := range e.Users {
		roles, err := userExportRoles(ctx, &user)
		if err != nil {
			return nil, err
		}

		rows = append(rows, []any{
			user.ID,
			user.FirstName,
			user.LastName,
			user.Age,
			userExportGender(user),
			user.Country,
			user.City,
			user.Street,
			user.Postcode,
			user.Email,
			roles,
			userStatus(user),
			userOnboarding(user),
			user.CreatedAt.Format("2006-01-02 15:04:05"),
			user.UpdatedAt.Format("2006-01-02 15:04:05"),
		})
	}

	return rows, nil
}

// userExportGender answers the gender name the PHP
// GenderType::getName produces: the enum member's name capitalized
// ("Male", "Female"), empty for no gender. The Go enum answers "MALE" and
// "FEMALE"; the port capitalizes them the way PHP's constant names read
// (see port/packages/auth/deviations.md).
func userExportGender(user User) string {
	if user.Gender == nil {
		return ""
	}

	name, ok := GenderTypeEnum.GetName(Gender(*user.Gender))
	if !ok {
		return ""
	}

	// The PHP constant names read "Male" and "Female"; the Go enum member
	// names are upper case, so the port lower-cases and capitalizes them.
	return ucfirst(strings.ToLower(name))
}

// userExportRoles answers the user's role names, the PHP getRoles: the
// UserRole members the user holds, in declaration order, each capitalized
// and joined with ", ".
func userExportRoles(ctx context.Context, user *User) (string, error) {
	var roles []string

	for _, member := range []core.UserRole{core.UserRoleStudent, core.UserRoleTutor, core.UserRoleAdmin} {
		holds, err := permissions.HasRole(ctx, &user.User, string(member))
		if err != nil {
			return "", err
		}

		if holds {
			roles = append(roles, ucfirst(string(member)))
		}
	}

	return strings.Join(roles, ", "), nil
}

// userStatus answers the user's status, the PHP is_active ? 'Active' :
// 'Inactive'.
func userStatus(user User) string {
	if user.IsActive {
		return "Active"
	}

	return "Inactive"
}

// userOnboarding answers the user's onboarding state, the PHP
// onboarding_completed ? 'Completed' : 'Waiting'.
func userOnboarding(user User) string {
	if user.OnboardingCompleted {
		return "Completed"
	}

	return "Waiting"
}

// Xlsx writes the export as an xlsx workbook and answers its bytes: the
// headings on the first row and one row per user below, the way
// Maatwebsite's Excel::download renders the export. The PHP export serves
// CSV and XLSX through the writer type; the Go port serves XLSX here and
// the CSV counterpart lands with the csv-users package's port (see
// port/packages/auth/deviations.md).
func (e UsersExport) Xlsx(ctx context.Context) ([]byte, error) {
	rows, err := e.Rows(ctx)
	if err != nil {
		return nil, err
	}

	file := excelize.NewFile()
	defer file.Close()

	const sheet = "Sheet1"

	for col, heading := range e.Headings() {
		cell, err := excelize.CoordinatesToCellName(col+1, 1)
		if err != nil {
			return nil, err
		}

		if err := file.SetCellValue(sheet, cell, heading); err != nil {
			return nil, err
		}
	}

	for rowNum, row := range rows {
		for col, value := range row {
			cell, err := excelize.CoordinatesToCellName(col+1, rowNum+2)
			if err != nil {
				return nil, err
			}

			if err := file.SetCellValue(sheet, cell, value); err != nil {
				return nil, fmt.Errorf("writing %s: %w", cell, err)
			}
		}
	}

	buffer, err := file.WriteToBuffer()
	if err != nil {
		return nil, err
	}

	return buffer.Bytes(), nil
}