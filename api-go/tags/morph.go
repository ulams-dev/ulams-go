package tags

// courseAlias is the morph alias of Ulams\Courses\Models\Course, the tag
// owner the courses package publishes. UniqueTagsFromActiveCourses filters
// the morphable_type column by it.
const courseAlias = "course"

// morphAliases is the alias → class name table for the model classes that
// own tags: a minimal local copy of the core MorphMap
// (Ulams\Core\Support\MorphMap). The PHP application stores a morph alias in
// morphable_type and the API shows the class name — the MorphType cast
// canonicalises class names to aliases on write and resolves aliases to
// class names on read (HasMorphTypeColumns merges the cast onto the column).
//
// The entries are the tag owners the PHP application maps: courses
// (course, lesson, topic), cart (product, order, order_item), webinar
// (webinar) and the user model. The full map belongs to the core port, and
// the compat package will carry the shared morph helper later; see
// port/packages/tags/deviations.md.
var morphAliases = map[string]string{
	courseAlias:  `Ulams\Courses\Models\Course`,
	"lesson":     `Ulams\Courses\Models\Lesson`,
	"topic":      `Ulams\Courses\Models\Topic`,
	"product":    `Ulams\Cart\Models\Product`,
	"order":      `Ulams\Cart\Models\Order`,
	"order_item": `Ulams\Cart\Models\OrderItem`,
	"webinar":    `Ulams\Webinar\Models\Webinar`,
	"user":       `Ulams\Core\Models\User`,
}

// canonicalMorphType is the Go counterpart of MorphMap::canonical: what to
// store for a value that is an alias or a class name. An alias stays, a
// known class name becomes its alias, anything else passes through
// unchanged, the way PHP passes unmapped values through.
func canonicalMorphType(v string) string {
	if _, isAlias := morphAliases[v]; isAlias {
		return v
	}

	for alias, class := range morphAliases {
		if class == v {
			return alias
		}
	}

	return v
}

// morphClassOf is the Go counterpart of MorphMap::classOf: the class behind
// an alias. A known alias becomes its class name, anything else — including
// a class name or an unknown alias — passes through unchanged.
func morphClassOf(v string) string {
	if class, ok := morphAliases[v]; ok {
		return class
	}

	return v
}
