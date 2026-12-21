package bookmarksnotes

// morphAliases is the alias → class name table for the model classes that
// own bookmarks: a minimal local copy of the core MorphMap
// (Ulams\Core\Support\MorphMap). The PHP application stores a morph alias in
// bookmarkable_type and the API shows the class name — the MorphType cast
// canonicalises class names to aliases on write and resolves aliases to
// class names on read (HasMorphTypeColumns merges the cast onto the column).
//
// The entries are the bookmark owners the PHP application maps: the courses
// package (course, lesson, topic) and the core user model. The full map
// belongs to the core port, and the compat package will carry the shared
// morph helper later; see port/packages/bookmarks_notes/deviations.md.
var morphAliases = map[string]string{
	"course": `Ulams\Courses\Models\Course`,
	"lesson": `Ulams\Courses\Models\Lesson`,
	"topic":  `Ulams\Courses\Models\Topic`,
	"user":   `Ulams\Core\Models\User`,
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