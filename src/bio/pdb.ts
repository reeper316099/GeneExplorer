// AlphaFold confidence bands. Structure files are read in Go (goport/internal/bio).

/** Confidence band for a pLDDT value, using AlphaFold's published cut-offs (90 / 70 / 50). */
export function plddtBand(plddt: number): 'very_high' | 'confident' | 'low' | 'very_low' {
  if (plddt > 90) return 'very_high';
  if (plddt > 70) return 'confident';
  if (plddt > 50) return 'low';
  return 'very_low';
}
