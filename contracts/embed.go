package contracts

import _ "embed"

//go:embed openapi/openapi.yaml
var OpenAPIYAML []byte

//go:embed schemas/ast/v1/ast.schema.json
var ASTSchemaJSON []byte

//go:embed schemas/proposal-operation/v1/operation.schema.json
var ProposalOperationSchemaJSON []byte

//go:embed schemas/extraction/v1/candidates.schema.json
var ExtractionCandidatesSchemaJSON []byte

//go:embed schemas/import-plan/v1/generation.schema.json
var ImportPlanGenerationSchemaJSON []byte

//go:embed schemas/import-plan/v1/fidelity.schema.json
var ImportPlanFidelitySchemaJSON []byte

//go:embed schemas/document-parsing/v1/page-layout.schema.json
var DocumentPageLayoutSchemaJSON []byte

//go:embed schemas/document-parsing/v1/region-analysis.schema.json
var DocumentRegionAnalysisSchemaJSON []byte
