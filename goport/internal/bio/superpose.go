package bio

import (
	"errors"
	"math"

	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
)

// Vec3 is a point in space.
type Vec3 = [3]float64

// Superposition is the rigid motion that best moves one point set onto another.
type Superposition struct {
	Rotation    [9]float64 `json:"rotation"` // row-major; a moved point is R*p + Translation
	Translation Vec3       `json:"translation"`
	RMSD        float64    `json:"rmsd"` // in the input's unit (Angstrom for PDB coordinates)
	N           int        `json:"n"`
}

// Errors from Superpose.
var (
	ErrLengthMismatch = errors.New("Point lists must have the same length.")
	ErrTooFewPoints   = errors.New("At least 3 point pairs are needed to superpose.")
	ErrNotFinite      = errors.New("Coordinates must be finite numbers.")
)

// centroid is the mean of a list of points.
func centroid(p []Vec3) Vec3 {
	var c Vec3
	for _, v := range p {
		c[0] += v[0]
		c[1] += v[1]
		c[2] += v[2]
	}
	n := float64(len(p))
	return Vec3{c[0] / n, c[1] / n, c[2] / n}
}

// sign is JavaScript's Math.sign for non-NaN numbers.
func sign(v float64) float64 {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	default:
		return v
	}
}

// largestEigenvector4 diagonalises a symmetric 4x4 matrix with cyclic Jacobi rotations and returns the
// eigenvector of the largest eigenvalue.
func largestEigenvector4(m [4][4]float64) [4]float64 {
	a := m
	v := [4][4]float64{{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}, {0, 0, 0, 1}}
	for sweep := 0; sweep < 60; sweep++ {
		off := 0.0
		for p := 0; p < 3; p++ {
			for q := p + 1; q < 4; q++ {
				off += float64(a[p][q] * a[p][q])
			}
		}
		if off < 1e-30 {
			break
		}
		for p := 0; p < 3; p++ {
			for q := p + 1; q < 4; q++ {
				apq := a[p][q]
				if math.Abs(apq) < 1e-300 {
					continue
				}
				theta := (a[q][q] - a[p][p]) / (2 * apq)
				st := sign(theta)
				if theta == 0 || math.IsNaN(theta) { // JavaScript: Math.sign(theta || 1)
					st = 1
				}
				t := st / (math.Abs(theta) + math.Sqrt(float64(theta*theta)+1))
				c := 1 / math.Sqrt(float64(t*t)+1)
				s := t * c
				for k := 0; k < 4; k++ {
					akp, akq := a[k][p], a[k][q]
					a[k][p] = float64(c*akp) - float64(s*akq)
					a[k][q] = float64(s*akp) + float64(c*akq)
				}
				for k := 0; k < 4; k++ {
					apk, aqk := a[p][k], a[q][k]
					a[p][k] = float64(c*apk) - float64(s*aqk)
					a[q][k] = float64(s*apk) + float64(c*aqk)
				}
				for k := 0; k < 4; k++ {
					vkp, vkq := v[k][p], v[k][q]
					v[k][p] = float64(c*vkp) - float64(s*vkq)
					v[k][q] = float64(s*vkp) + float64(c*vkq)
				}
			}
		}
	}
	best := 0
	for i := 1; i < 4; i++ {
		if a[i][i] > a[best][best] {
			best = i
		}
	}
	return [4]float64{v[0][best], v[1][best], v[2][best], v[3][best]}
}

// Apply moves one point by a rotation (row-major) and translation.
func Apply(r [9]float64, t Vec3, p Vec3) Vec3 {
	// float64(...) around each product prevents fused multiply-add, matching JavaScript's rounding.
	return Vec3{
		float64(r[0]*p[0]) + float64(r[1]*p[1]) + float64(r[2]*p[2]) + t[0],
		float64(r[3]*p[0]) + float64(r[4]*p[1]) + float64(r[5]*p[2]) + t[1],
		float64(r[6]*p[0]) + float64(r[7]*p[1]) + float64(r[8]*p[2]) + t[2],
	}
}

// RMSD is the root-mean-square distance between two equal-length point lists, without moving them.
func RMSD(a, b []Vec3) float64 {
	sum := 0.0
	for i := range a {
		dx, dy, dz := a[i][0]-b[i][0], a[i][1]-b[i][1], a[i][2]-b[i][2]
		sum += float64(dx*dx) + float64(dy*dy) + float64(dz*dz)
	}
	return math.Sqrt(sum / float64(len(a)))
}

// Superpose finds the rotation and translation that move `moving` onto `fixed` with the smallest RMSD.
// The result is always a proper rotation, never a mirror image.
func Superpose(moving, fixed []Vec3) (Superposition, error) {
	if len(moving) != len(fixed) {
		return Superposition{}, ErrLengthMismatch
	}
	if len(moving) < 3 {
		return Superposition{}, ErrTooFewPoints
	}
	for _, set := range [][]Vec3{moving, fixed} {
		for _, p := range set {
			if !finite(p[0], p[1], p[2]) {
				return Superposition{}, ErrNotFinite
			}
		}
	}
	ca, cb := centroid(moving), centroid(fixed)
	var sxx, sxy, sxz, syx, syy, syz, szx, szy, szz float64
	for i := range moving {
		ax, ay, az := moving[i][0]-ca[0], moving[i][1]-ca[1], moving[i][2]-ca[2]
		bx, by, bz := fixed[i][0]-cb[0], fixed[i][1]-cb[1], fixed[i][2]-cb[2]
		sxx += float64(ax * bx)
		sxy += float64(ax * by)
		sxz += float64(ax * bz)
		syx += float64(ay * bx)
		syy += float64(ay * by)
		syz += float64(ay * bz)
		szx += float64(az * bx)
		szy += float64(az * by)
		szz += float64(az * bz)
	}
	q := largestEigenvector4([4][4]float64{
		{sxx + syy + szz, syz - szy, szx - sxz, sxy - syx},
		{syz - szy, sxx - syy - szz, sxy + syx, szx + sxz},
		{szx - sxz, sxy + syx, -sxx + syy - szz, syz + szy},
		{sxy - syx, szx + sxz, syz + szy, -sxx - syy + szz},
	})
	norm := jsnum.Hypot(q[0], q[1], q[2], q[3]) // Math.hypot, as the TypeScript code uses
	if norm == 0 {
		norm = 1
	}
	w, x, y, z := q[0]/norm, q[1]/norm, q[2]/norm, q[3]/norm
	// float64(...) around each product keeps Go from fusing multiply-adds, matching JavaScript.
	r := [9]float64{
		float64(w*w) + float64(x*x) - float64(y*y) - float64(z*z), 2 * (float64(x*y) - float64(w*z)), 2 * (float64(x*z) + float64(w*y)),
		2 * (float64(x*y) + float64(w*z)), float64(w*w) - float64(x*x) + float64(y*y) - float64(z*z), 2 * (float64(y*z) - float64(w*x)),
		2 * (float64(x*z) - float64(w*y)), 2 * (float64(y*z) + float64(w*x)), float64(w*w) - float64(x*x) - float64(y*y) + float64(z*z),
	}
	rc := Apply(r, Vec3{}, ca)
	t := Vec3{cb[0] - rc[0], cb[1] - rc[1], cb[2] - rc[2]}
	moved := make([]Vec3, len(moving))
	for i, p := range moving {
		moved[i] = Apply(r, t, p)
	}
	return Superposition{Rotation: r, Translation: t, RMSD: RMSD(moved, fixed), N: len(moving)}, nil
}
