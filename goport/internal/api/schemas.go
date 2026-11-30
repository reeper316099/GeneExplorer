package api

// Response shapes, field for field the zod schemas in src/api/schemas.ts (same order, so the first
// problem reported is the same one). Only fields the app reads are listed; others are ignored.

type (
	str     = Req[string]
	num     = Req[float64]
	optStr  = Opt[string]
	optNum  = Opt[float64]
	optBool = Opt[bool]
	value   = struct {
		Value str `json:"value"`
	}
	fullName = struct {
		FullName Req[value] `json:"fullName"`
	}
)

// ---------- UniProt

type uniprotEvidence struct {
	EvidenceCode optStr `json:"evidenceCode"`
}

type uniprotPos struct {
	Value    optNum `json:"value"`
	Modifier optStr `json:"modifier"`
}

type uniprotComment struct {
	CommentType Req[string] `json:"commentType"`
	Texts       Opt[[]struct {
		Value     str                    `json:"value"`
		Evidences Opt[[]uniprotEvidence] `json:"evidences"`
	}] `json:"texts"`
	SubcellularLocations Opt[[]struct {
		Location Opt[value] `json:"location"`
	}] `json:"subcellularLocations"`
	Isoforms Opt[[]struct {
		Name                  Req[value]    `json:"name"`
		IsoformIDs            Req[[]string] `json:"isoformIds"`
		IsoformSequenceStatus str           `json:"isoformSequenceStatus"`
	}] `json:"isoforms"`
}

type uniprotFeature struct {
	Type        str    `json:"type"`
	Description optStr `json:"description"`
	Location    Req[struct {
		Start Req[uniprotPos] `json:"start"`
		End   Req[uniprotPos] `json:"end"`
	}] `json:"location"`
}

type uniprotXref struct {
	Database   str `json:"database"`
	ID         str `json:"id"`
	Properties Opt[[]struct {
		Key   str `json:"key"`
		Value str `json:"value"`
	}] `json:"properties"`
	IsoformID optStr `json:"isoformId"`
}

type uniprotActive struct {
	EntryType        str `json:"entryType"`
	PrimaryAccession str `json:"primaryAccession"`
	UniProtkbID      str `json:"uniProtkbId"`
	EntryAudit       Req[struct {
		LastAnnotationUpdateDate str `json:"lastAnnotationUpdateDate"`
		EntryVersion             num `json:"entryVersion"`
		SequenceVersion          num `json:"sequenceVersion"`
	}] `json:"entryAudit"`
	AnnotationScore num `json:"annotationScore"`
	Organism        Req[struct {
		ScientificName str           `json:"scientificName"`
		CommonName     optStr        `json:"commonName"`
		TaxonID        num           `json:"taxonId"`
		Lineage        Opt[[]string] `json:"lineage"`
	}] `json:"organism"`
	ProteinExistence   str `json:"proteinExistence"`
	ProteinDescription Req[struct {
		RecommendedName  Opt[fullName]   `json:"recommendedName"`
		SubmissionNames  Opt[[]fullName] `json:"submissionNames"`
		AlternativeNames Opt[[]fullName] `json:"alternativeNames"`
	}] `json:"proteinDescription"`
	Genes Opt[[]struct {
		GeneName Opt[value]   `json:"geneName"`
		Synonyms Opt[[]value] `json:"synonyms"`
	}] `json:"genes"`
	Comments                 Opt[[]uniprotComment] `json:"comments"`
	Features                 Opt[[]uniprotFeature] `json:"features"`
	UniProtKBCrossReferences Opt[[]uniprotXref]    `json:"uniProtKBCrossReferences"`
	Sequence                 Req[struct {
		Value  str `json:"value"`
		Length num `json:"length"`
	}] `json:"sequence"`
}

type uniprotInactive struct {
	EntryType        str `json:"entryType"`
	PrimaryAccession str `json:"primaryAccession"`
	InactiveReason   Req[struct {
		InactiveReasonType str           `json:"inactiveReasonType"`
		DeletedReason      optStr        `json:"deletedReason"`
		MergeDemergeTo     Opt[[]string] `json:"mergeDemergeTo"`
	}] `json:"inactiveReason"`
}

type uniprotSearch struct {
	Results Req[[]struct {
		EntryType        str    `json:"entryType"`
		PrimaryAccession str    `json:"primaryAccession"`
		UniProtkbID      optStr `json:"uniProtkbId"`
		Organism         Opt[struct {
			TaxonID        num    `json:"taxonId"`
			ScientificName optStr `json:"scientificName"`
			CommonName     optStr `json:"commonName"`
		}] `json:"organism"`
		Genes Opt[[]struct {
			GeneName Opt[value] `json:"geneName"`
		}] `json:"genes"`
		ProteinDescription Opt[struct {
			RecommendedName Opt[fullName]   `json:"recommendedName"`
			SubmissionNames Opt[[]fullName] `json:"submissionNames"`
		}] `json:"proteinDescription"`
		Sequence Opt[struct {
			Length num `json:"length"`
		}] `json:"sequence"`
	}] `json:"results"`
}

type uniprotTaxonomySearch struct {
	Results Req[[]struct {
		ScientificName str     `json:"scientificName"`
		CommonName     optStr  `json:"commonName"`
		TaxonID        num     `json:"taxonId"`
		Rank           optStr  `json:"rank"`
		Active         optBool `json:"active"`
		Hidden         optBool `json:"hidden"`
		Statistics     Opt[struct {
			ReviewedProteinCount optNum `json:"reviewedProteinCount"`
		}] `json:"statistics"`
	}] `json:"results"`
}

// ---------- NCBI Datasets

type ncbiRange struct {
	Begin       str    `json:"begin"`
	End         str    `json:"end"`
	Orientation optStr `json:"orientation"`
}

type ncbiGoTerm struct {
	Name         str `json:"name"`
	GoID         str `json:"go_id"`
	EvidenceCode str `json:"evidence_code"`
}

type ncbiGene struct {
	GeneID                str           `json:"gene_id"`
	Symbol                str           `json:"symbol"`
	Description           optStr        `json:"description"`
	TaxID                 str           `json:"tax_id"`
	Taxname               str           `json:"taxname"`
	CommonName            optStr        `json:"common_name"`
	Type                  str           `json:"type"`
	Chromosomes           Opt[[]string] `json:"chromosomes"`
	NomenclatureAuthority Opt[struct {
		Authority  str `json:"authority"`
		Identifier str `json:"identifier"`
	}] `json:"nomenclature_authority"`
	SwissProtAccessions Opt[[]string] `json:"swiss_prot_accessions"`
	EnsemblGeneIDs      Opt[[]string] `json:"ensembl_gene_ids"`
	Synonyms            Opt[[]string] `json:"synonyms"`
	Annotations         Opt[[]struct {
		AssemblyAccession     optStr `json:"assembly_accession"`
		AssemblyName          optStr `json:"assembly_name"`
		AnnotationName        optStr `json:"annotation_name"`
		AnnotationReleaseDate optStr `json:"annotation_release_date"`
		GenomicLocations      Opt[[]struct {
			GenomicAccessionVersion str            `json:"genomic_accession_version"`
			SequenceName            optStr         `json:"sequence_name"`
			GenomicRange            Req[ncbiRange] `json:"genomic_range"`
		}] `json:"genomic_locations"`
	}] `json:"annotations"`
	Summary Opt[[]struct {
		Description optStr `json:"description"`
	}] `json:"summary"`
	MapLocations Opt[[]struct {
		MapType  str `json:"map_type"`
		MapValue str `json:"map_value"`
	}] `json:"map_locations"`
	AlternateNames Opt[[]string] `json:"alternate_names"`
	GeneOntology   Opt[struct {
		MolecularFunctions  Opt[[]ncbiGoTerm] `json:"molecular_functions"`
		BiologicalProcesses Opt[[]ncbiGoTerm] `json:"biological_processes"`
		CellularComponents  Opt[[]ncbiGoTerm] `json:"cellular_components"`
	}] `json:"gene_ontology"`
}

type ncbiGeneReports struct {
	Reports Opt[[]struct {
		Gene Req[ncbiGene] `json:"gene"`
	}] `json:"reports"`
	TotalCount optNum `json:"total_count"`
	Messages   Opt[[]struct {
		Warning Opt[struct {
			GeneWarningCode optStr `json:"gene_warning_code"`
			Message         optStr `json:"message"`
		}] `json:"warning"`
		Error Opt[struct {
			Message optStr `json:"message"`
		}] `json:"error"`
	}] `json:"messages"`
}

type ncbiTaxonNodes struct {
	TaxonomyNodes Req[[]struct {
		Taxonomy Req[struct {
			TaxID             num            `json:"tax_id"`
			OrganismName      str            `json:"organism_name"`
			GenbankCommonName optStr         `json:"genbank_common_name"`
			Rank              optStr         `json:"rank"`
			Lineage           Opt[[]float64] `json:"lineage"`
		}] `json:"taxonomy"`
	}] `json:"taxonomy_nodes"`
}

type ncbiTaxonSuggest struct {
	SciNameAndIDs Opt[[]struct {
		SciName    str    `json:"sci_name"`
		TaxID      str    `json:"tax_id"`
		CommonName optStr `json:"common_name"`
		Rank       optStr `json:"rank"`
	}] `json:"sci_name_and_ids"`
}

type ncbiProductReport struct {
	Reports Opt[[]struct {
		Product Req[struct {
			GeneID      str `json:"gene_id"`
			Transcripts Opt[[]struct {
				AccessionVersion optStr `json:"accession_version"`
				Protein          Opt[struct {
					AccessionVersion str    `json:"accession_version"`
					Name             optStr `json:"name"`
					Length           optNum `json:"length"`
				}] `json:"protein"`
				Name           optStr `json:"name"`
				Type           optStr `json:"type"`
				Length         optNum `json:"length"`
				SelectCategory optStr `json:"select_category"`
				CDS            Opt[struct {
					Range Opt[[]struct {
						Begin str `json:"begin"`
						End   str `json:"end"`
					}] `json:"range"`
				}] `json:"cds"`
				GenomicLocations Opt[[]struct {
					GenomicAccessionVersion str            `json:"genomic_accession_version"`
					SequenceName            optStr         `json:"sequence_name"`
					GenomicRange            Req[ncbiRange] `json:"genomic_range"`
					Exons                   Opt[[]struct {
						Begin str `json:"begin"`
						End   str `json:"end"`
						Order num `json:"order"`
					}] `json:"exons"`
				}] `json:"genomic_locations"`
			}] `json:"transcripts"`
		}] `json:"product"`
	}] `json:"reports"`
}

type ncbiSequenceReports struct {
	Reports Opt[[]struct {
		RefseqAccession              optStr `json:"refseq_accession"`
		GenbankAccession             optStr `json:"genbank_accession"`
		ChrName                      optStr `json:"chr_name"`
		SequenceName                 optStr `json:"sequence_name"`
		Length                       num    `json:"length"`
		AssignedMoleculeLocationType optStr `json:"assigned_molecule_location_type"`
	}] `json:"reports"`
}

// ---------- AlphaFold DB

type alphafoldModel struct {
	EntryID                str    `json:"entryId"`
	UniprotAccession       str    `json:"uniprotAccession"`
	LatestVersion          num    `json:"latestVersion"`
	ModelCreatedDate       str    `json:"modelCreatedDate"`
	GlobalMetricValue      num    `json:"globalMetricValue"`
	FractionPlddtVeryLow   num    `json:"fractionPlddtVeryLow"`
	FractionPlddtLow       num    `json:"fractionPlddtLow"`
	FractionPlddtConfident num    `json:"fractionPlddtConfident"`
	FractionPlddtVeryHigh  num    `json:"fractionPlddtVeryHigh"`
	Sequence               str    `json:"sequence"`
	PdbURL                 str    `json:"pdbUrl"`
	CifURL                 str    `json:"cifUrl"`
	PaeImageURL            optStr `json:"paeImageUrl"`
	UniprotStart           optNum `json:"uniprotStart"`
	UniprotEnd             optNum `json:"uniprotEnd"`
	ToolUsed               str    `json:"toolUsed"`
}

// ---------- OrthoDB

type orthodbSearch struct {
	Data    NullReq[[]string] `json:"data"`
	Status  optStr            `json:"status"`
	Bigdata Null[[]struct {
		ID        str         `json:"id"`
		Name      optStr      `json:"name"`
		LevelName optStr      `json:"level_name"`
		GeneCount Opt[StrNum] `json:"gene_count"`
		PresentIn Opt[StrNum] `json:"present_in"`
	}] `json:"bigdata"`
}

type orthodbOrthologs struct {
	Status optStr `json:"status"`
	Data   Req[[]struct {
		Genes Req[[]struct {
			GeneID Req[struct {
				ID    str    `json:"id"`
				Param optStr `json:"param"`
			}] `json:"gene_id"`
			Description optStr      `json:"description"`
			Aas         Opt[StrNum] `json:"aas"`
		}] `json:"genes"`
		Organism Req[struct {
			ID          str    `json:"id"`
			Name        str    `json:"name"`
			Description optStr `json:"description"`
		}] `json:"organism"`
	}] `json:"data"`
}

type orthodbIDDesc struct {
	ID          str    `json:"id"`
	Description optStr `json:"description"`
}

type orthodbGroup struct {
	Status optStr `json:"status"`
	Data   Req[struct {
		ID              str                  `json:"id"`
		Name            optStr               `json:"name"`
		LevelName       optStr               `json:"level_name"`
		ECnumber        Opt[[]orthodbIDDesc] `json:"ECnumber"`
		InterproDomains Opt[[]struct {
			ID          str    `json:"id"`
			Description optStr `json:"description"`
			Count       optNum `json:"count"`
		}] `json:"interpro_domains"`
		PhyleticProfile Opt[struct {
			GeneCount    optNum `json:"gene_count"`
			SpeciesCount optNum `json:"species_count"`
			PresentIn    optNum `json:"present_in"`
		}] `json:"phyletic_profile"`
	}] `json:"data"`
}
