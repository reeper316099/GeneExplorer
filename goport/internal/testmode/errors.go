package testmode

import "errors"

// errNotBuilt is returned when fixture mode is used in a build without the testmode tag.
var errNotBuilt = errors.New("testmode: not compiled into this build")
