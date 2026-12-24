package settings

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"go.laravel.com/model"
	"go.laravel.com/storage"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/tenancy"
)

// This file ports the settings package's theme logo endpoints, the ones
// api/packages/settings/src/routes.php registers behind the auth:api
// middleware under the api/admin prefix:
//
//	POST   api/admin/theme/logo Admin\ThemeLogoController@store
//	DELETE api/admin/theme/logo Admin\ThemeLogoController@destroy
//
// The upload takes a PNG or an SVG of at most 200 KB, detects the type from
// the content (never from the client's name or header), sanitises an SVG
// against the allow-list (SvgSanitizer, task 101205) and stores the file on
// the tenant's disk under a random name, then saves it as the theme.logo
// setting (SettingsService::put) with an optional text alternative as
// theme.logoAlt. Replacing an existing logo removes the old file; the delete
// endpoint removes the file and both settings. The policy checks ride on the
// routes as permissions middleware (see routes.go): the update policy allows
// settings_update (SettingsPolicy::update), the Go counterpart of the PHP
// Gate::allows('update', Setting::class) the FormRequest and the controller
// run. The POST route carries the throttle:20,1,theme-logo limiter the PHP
// route carries.
//
// The envelopes are the compat envelopes: the store answers compat.OK with
// the stored logo's shape, the delete answers the sendSuccess body without a
// data key. See port/packages/settings/deviations.md.

// The theme logo constants: ThemeLogoController::DIRECTORY, the size and
// pixel bounds ThemeLogoRequest carries and the logoAlt key the controller
// writes.
const (
	themeLogoDirectory = "theme"
	themeLogoMaxBytes  = 200 * 1024
	themeLogoMaxPixels = 4096
	themeLogoAltKey    = "logoAlt"
)

// themeLogoFilePattern matches the file names this endpoint stores, the PHP
// controller's preg_match('#^theme/logo-[0-9a-f-]{36}\.(png|svg)$#'): the
// forget step only deletes a file the endpoint itself stored.
var themeLogoFilePattern = regexp.MustCompile(`^theme/logo-[0-9a-f-]{36}\.(png|svg)$`)

// pngSignature is the eight bytes every PNG starts with; the content check
// reads them the way ThemeLogoRequest::withValidator does.
var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// ThemeLogo is the Go counterpart of ThemeLogoRequest
// (api/packages/settings/src/Http/Requests/Admin/ThemeLogoRequest.php): the
// input the logo upload validates. The PHP FormRequest carries the rules
// 'logo' => required|file and 'alt' => nullable|string|max:120, and its
// withValidator hook detects the type from the content, checks the size and
// pixel bounds and sanitises an SVG. The Go port keeps the same split: the
// Rules method carries the field rules, and the content rule (checkContent)
// is the counterpart of the withValidator hook — it records the detected
// type, the bytes to store and the dimensions on the struct, the way the PHP
// FormRequest records $type, $svg and $size. The authorize() policy check
// (the update policy) rides on the route as permissions middleware.
type ThemeLogo struct {
	Logo *web.Upload `json:"logo"`
	Alt  string      `json:"alt"`

	// The detection results the content rule records, the Go counterpart of
	// ThemeLogoRequest's $type, $svg and $size fields. The binder skips
	// unexported fields, so a client cannot set them.
	ext      string
	contents []byte
	width    int
	height   int
	hasSize  bool
}

// Rules validates the input the way ThemeLogoRequest::rules does: the logo is
// a required uploaded file whose content decides its type, and the alt text
// is optional text of at most 120 characters. The content rule is the
// counterpart of the FormRequest's withValidator hook.
func (f *ThemeLogo) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Logo, rule.Required, rule.File, rule.Func(f.checkContent)),
		rule.Field(&f.Alt, rule.String, rule.Max(themeAltMax)),
	)
}

// mime is the Go counterpart of ThemeLogoRequest::mime: the content type of
// the detected file.
func (f *ThemeLogo) mime() string {
	if f.ext == "svg" {
		return "image/svg+xml"
	}

	return "image/png"
}

// checkContent is the Go counterpart of ThemeLogoRequest::withValidator: it
// reads the uploaded file, bounds its size, detects the type from the content
// (the PNG magic bytes, else a text sniff the PHP finfo allow-list stands in
// for), checks the PNG's pixel bounds and sanitises an SVG. It records the
// detected type, the bytes to store and the dimensions on the form, the way
// the PHP hook records $type, $svg and $size. A failed check answers the
// message the PHP validator adds to the logo field.
func (f *ThemeLogo) checkContent(_ context.Context, field validation.Field) error {
	if f.Logo == nil {
		// The required rule reports the missing file.
		return nil
	}

	file, err := f.Logo.Open()
	if err != nil {
		return field.Fail("The logo could not be read.")
	}
	defer file.Close()

	contents, err := io.ReadAll(file)
	if err != nil {
		return field.Fail("The logo could not be read.")
	}

	if int64(len(contents)) > themeLogoMaxBytes {
		return field.Fail("The logo may not be larger than 200 KB.")
	}

	if bytes.HasPrefix(contents, pngSignature) {
		width, height, ok := pngHeaderSize(contents)
		if !ok || width < 1 || height < 1 {
			return field.Fail("The file is not a valid PNG image.")
		}
		if width > themeLogoMaxPixels || height > themeLogoMaxPixels {
			return field.Fail("The logo may not be larger than 4096 pixels in either direction.")
		}

		f.ext = "png"
		f.contents = contents
		f.width, f.height, f.hasSize = width, height, true

		return nil
	}

	// Not a PNG: it can only be an SVG, and it has to prove it.
	if !logoSniffTextual(contents) {
		return field.Fail("The logo must be a PNG or SVG file.")
	}

	sanitised, err := Sanitize(string(contents))
	if err != nil {
		return field.Fail(err.Error())
	}

	f.ext = "svg"
	f.contents = []byte(sanitised)
	if size, err := Size(sanitised); err == nil {
		f.width, f.height, f.hasSize = size[0], size[1], true
	}

	return nil
}

// pngHeaderSize is the Go counterpart of PHP's getimagesize for a PNG: it
// reads the width and height from the IHDR chunk of the header, never
// decoding the image. It answers false when the bytes are not a well-formed
// PNG header, the way getimagesize answers false.
func pngHeaderSize(contents []byte) (int, int, bool) {
	if len(contents) < 24 || !bytes.HasPrefix(contents, pngSignature) {
		return 0, 0, false
	}
	if binary.BigEndian.Uint32(contents[8:12]) != 13 || string(contents[12:16]) != "IHDR" {
		return 0, 0, false
	}

	return int(binary.BigEndian.Uint32(contents[16:20])), int(binary.BigEndian.Uint32(contents[20:24])), true
}

// logoSniffTextual is the Go counterpart of the PHP finfo check: the PHP
// reads the file's MIME type and accepts image/svg+xml, text/xml,
// application/xml, text/plain and text/html, refusing everything else with
// "The logo must be a PNG or SVG file." The Go port sniffs the content with
// http.DetectContentType and accepts the text and XML types it answers; an
// empty file is refused the way PHP's finfo refuses it (inode/x-empty is not
// in the allow-list). The sanitizer makes the final decision on what the text
// is. See port/packages/settings/deviations.md.
func logoSniffTextual(contents []byte) bool {
	if len(contents) == 0 {
		return false
	}

	switch sniffed := http.DetectContentType(contents); {
	case strings.HasPrefix(sniffed, "text/"),
		sniffed == "application/xml",
		sniffed == "image/svg+xml":
		return true
	default:
		return false
	}
}

// themeLogoResponse is the shape ThemeLogoController::store answers: the
// stored file's URL and name, its MIME type, the size of the stored bytes,
// the pixel dimensions (null when the SVG carries none) and the alt text
// (null when there is none).
type themeLogoResponse struct {
	URL    string  `json:"url"`
	Name   string  `json:"name"`
	Mime   string  `json:"mime"`
	Size   int     `json:"size"`
	Width  *int    `json:"width"`
	Height *int    `json:"height"`
	Alt    *string `json:"alt"`
}

// ThemeLogoStore is the Go port of Admin\ThemeLogoController::store: it
// stores the uploaded logo on the tenant's disk under a random name, saves it
// as the theme.logo setting (SettingsService::put) with an optional
// theme.logoAlt, removes the previous logo file and answers the stored logo's
// shape ("Logo saved.").
func ThemeLogoStore(r *web.Request) *web.Response {
	form, err := r.Validate[ThemeLogo]()
	if err != nil {
		return web.Fail(err)
	}

	disk, err := tenancy.Disk(r)
	if err != nil {
		return web.Fail(err)
	}

	path := themeLogoDirectory + "/logo-" + uuid.NewString() + "." + form.ext
	if err := disk.Put(r, path, form.contents); err != nil {
		return compat.Error(http.StatusInternalServerError, "The logo could not be stored.", nil)
	}

	forgetThemeLogoFile(r, disk)

	if _, err := Put(r, themeSettingsGroup, themeLogoKey, path, SettingTypeImage, true); err != nil {
		return web.Fail(err)
	}

	alt := strings.TrimSpace(form.Alt)
	if alt != "" {
		if _, err := Put(r, themeSettingsGroup, themeLogoAltKey, alt, SettingTypeText, true); err != nil {
			return web.Fail(err)
		}
	} else if _, err := model.Query[Setting]().
		WhereEq("group", themeSettingsGroup).
		WhereEq("key", themeLogoAltKey).
		Delete(r); err != nil {
		return web.Fail(err)
	}

	// The PHP controller answers $disk->url($path); the tenant's disk is the
	// platform's S3 bucket in production, whose url() always answers. The Go
	// tenancy.Disk falls back to a local directory beneath
	// storage/app/tenants when the platform has no S3 configured, and a built
	// local disk has no public URL, so the url degrades to the empty string
	// instead of failing the request. See port/packages/settings/deviations.md.
	link, err := disk.URL(r, path)
	if err != nil {
		link = ""
	}

	response := themeLogoResponse{
		URL:  link,
		Name: path,
		Mime: form.mime(),
		Size: len(form.contents),
	}
	if form.hasSize {
		response.Width = &form.width
		response.Height = &form.height
	}
	if alt != "" {
		response.Alt = &alt
	}

	return compat.OK(response, "Logo saved.")
}

// ThemeLogoDestroy is the Go port of Admin\ThemeLogoController::destroy: it
// removes the stored logo file and both theme settings (theme.logo and
// theme.logoAlt) and answers the sendSuccess body without a data key
// ("Logo removed."). Deleting with nothing there succeeds the same way.
func ThemeLogoDestroy(r *web.Request) *web.Response {
	disk, err := tenancy.Disk(r)
	if err != nil {
		return web.Fail(err)
	}

	forgetThemeLogoFile(r, disk)

	if _, err := model.Query[Setting]().
		WhereEq("group", themeSettingsGroup).
		WhereIn("key", []string{themeLogoKey, themeLogoAltKey}).
		Delete(r); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, "Logo removed.")
}

// forgetThemeLogoFile is the Go port of ThemeLogoController::forget: it
// deletes the file of the current logo, when it is one this endpoint stored
// (the file name pattern check). A missing setting or a file the endpoint did
// not store is left alone; deleting a file that is already gone succeeds.
func forgetThemeLogoFile(r *web.Request, disk *storage.Disk) {
	setting, err := Find(r, themeSettingsGroup, themeLogoKey, nil)
	if err != nil {
		return
	}
	if !themeLogoFilePattern.MatchString(setting.Value) {
		return
	}

	_ = disk.Delete(r, setting.Value)
}