// Gene <-> protein identity. Two records are linked ONLY through database cross-references (NCBI lists the UniProt
// accession, and/or UniProt lists the NCBI Gene ID). A matching symbol alone is never accepted as identity. The check
// runs in Go (goport/internal/core/identity.go); these are its result types.

export type IdentityStatus =
  /** NCBI and UniProt each point at the other. */
  | 'confirmed'
  /** Only one database points at the other (NCBI only lists reviewed UniProt entries, so this is normal for TrEMBL). */
  | 'one_way'
  /** Neither database links them: they might merely share a symbol. Must be shown as unconfirmed. */
  | 'unconfirmed'
  /** Cross-references exist but point to different records. */
  | 'conflict';

export interface IdentityCheck {
  status: IdentityStatus;
  /** Human-readable reasons, each naming the database that said it (shown in the UI). */
  evidence: string[];
  /** same = identical taxon IDs; ancestor = UniProt uses a broader taxon (e.g. E. coli K-12 strain vs substrain); different = other organisms. */
  taxon: 'same' | 'ancestor' | 'different';
}
