package mdlex

// IsASCIIAlpha reports whether b is an ASCII letter ('A'-'Z' or 'a'-'z').
func IsASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// IsASCIILower reports whether b is an ASCII lowercase letter ('a'-'z').
func IsASCIILower(b byte) bool {
	return b >= 'a' && b <= 'z'
}

// IsASCIIDigit reports whether b is an ASCII decimal digit ('0'-'9').
func IsASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

// IsASCIIAlnum reports whether b is an ASCII letter or decimal digit.
func IsASCIIAlnum(b byte) bool {
	return IsASCIIAlpha(b) || IsASCIIDigit(b)
}

// IsASCIIPunct reports whether b is an ASCII punctuation character per CommonMark.
func IsASCIIPunct(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') ||
		(b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}

// IsASCIIControl reports whether b is an ASCII control byte (0x00-0x1F or 0x7F).
func IsASCIIControl(b byte) bool {
	return b < 0x20 || b == 0x7f
}
