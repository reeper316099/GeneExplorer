// Superposition types. Superposition runs in Go (goport/internal/bio).

export type Vec3 = readonly [number, number, number];

export interface Superposition {
  /** Row-major 3x3 rotation matrix R. A transformed point is R * p + translation. */
  rotation: readonly number[];
  translation: Vec3;
  /** Root-mean-square deviation in the same unit as the input (Angstrom for PDB coordinates). */
  rmsd: number;
  /** Number of point pairs used. */
  n: number;
}
