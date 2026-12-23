package models

type Schema struct {
	OID  uint32 `gorm:"column:oid"`
	Name string
}

type Type struct {
	OID                 uint32 `gorm:"column:oid"`
	SchemaName          string
	Name                string
	Kind                string
	BaseType            string
	BaseTypeOID         uint32 `gorm:"column:base_type_oid"`
	NotNull             bool
	DefaultExpression   string
	DomainChecks        string
	RangeSubtype        string
	RangeSubtypeOID     uint32 `gorm:"column:range_subtype_oid"`
	SubtypeOpclass      string
	RangeCollation      string
	CanonicalFunction   string
	SubtypeDiffFunction string
	MultirangeName      string
	EnumLabels          []string             `gorm:"-"`
	Attributes          []CompositeAttribute `gorm:"-"`
}

type CompositeAttribute struct {
	Name      string
	DataType  string
	Collation string
	TypeOID   uint32 `gorm:"column:type_oid"`
}

type Table struct {
	OID          uint32 `gorm:"column:oid"`
	SchemaName   string
	Name         string
	Comment      string
	HasComment   bool
	PartitionKey string
}

type Partition struct {
	OID          uint32 `gorm:"column:oid"`
	SchemaName   string
	Name         string
	ParentSchema string
	ParentName   string
	Bound        string
	PartitionKey string
	Comment      string
	HasComment   bool
	Depth        int
}

type ForeignTable struct {
	OID        uint32 `gorm:"column:oid"`
	SchemaName string
	Name       string
	ServerName string
	Options    string
	Columns    string
}

type Column struct {
	TableOID                uint32 `gorm:"column:table_oid"`
	SchemaName              string
	TableName               string
	Ordinal                 int
	Name                    string
	DataType                string
	Nullable                bool
	DefaultExpression       string
	DefaultOID              uint32 `gorm:"column:default_oid"`
	ParentDefaultOID        uint32 `gorm:"column:parent_default_oid"`
	ParentDefaultExpression string
	IdentityMode            string
	IdentitySequenceSchema  string
	IdentitySequenceName    string
	IdentityStart           string
	IdentityIncrement       string
	IdentityMin             string
	IdentityMax             string
	IdentityCache           string
	IdentityCycles          bool
	GeneratedMode           string
	GeneratedExpr           string
	Collation               string
	Comment                 string
	HasComment              bool
}

type TableConstraint struct {
	OID            uint32 `gorm:"column:oid"`
	TableOID       uint32 `gorm:"column:table_oid"`
	SchemaName     string
	TableName      string
	Name           string
	Kind           string
	Definition     string
	ReferencedName string
}

type Index struct {
	OID             uint32 `gorm:"column:oid"`
	SchemaName      string
	TableName       string
	Name            string
	Definition      string
	AccessMethod    string
	IsUnique        bool
	IsPartial       bool
	HasExpressions  bool
	IncludedColumns int
	StorageOptions  string
	Tablespace      string
}

type Routine struct {
	OID               uint32 `gorm:"column:oid"`
	SchemaName        string
	Name              string
	IdentityArguments string
	Kind              string
	Definition        string
}

type View struct {
	OID            uint32 `gorm:"column:oid"`
	SchemaName     string
	Name           string
	Kind           string
	Definition     string
	ColumnList     string
	Options        string
	AccessMethod   string
	StorageOptions string
	Tablespace     string
	IsPopulated    bool
}

type Trigger struct {
	OID        uint32 `gorm:"column:oid"`
	SchemaName string
	TableName  string
	TableKind  string
	Name       string
	Definition string
	Enabled    string
}

type Sequence struct {
	OID           uint32 `gorm:"column:oid"`
	OwnerTableOID uint32 `gorm:"column:owner_table_oid"`
	SchemaName    string
	Name          string
	DataType      string
	StartValue    string
	IncrementBy   string
	MinValue      string
	MaxValue      string
	CacheSize     string
	Cycles        bool
	OwnerSchema   string
	OwnerTable    string
	OwnerColumn   string
	IsIdentity    bool
}

type SequenceState struct {
	SchemaName string `json:"schema_name"`
	Name       string `json:"name"`
	LastValue  string `json:"last_value"`
	IsCalled   bool   `json:"is_called"`
}

type ColumnGeneration struct {
	SchemaName        string `json:"schema_name"`
	TableName         string `json:"table_name"`
	ColumnName        string `json:"column_name"`
	IsIdentity        bool   `json:"is_identity"`
	IdentityMode      string `json:"identity_mode"`
	DefaultExpression string `json:"default_expression"`
	SequenceSchema    string `json:"sequence_schema"`
	SequenceName      string `json:"sequence_name"`
}

type RunOrder []RunOrderObject

type RunOrderObject struct {
	File      string           `json:"file"`
	Name      string           `json:"name"`
	Order     int              `json:"order"`
	Phase     string           `json:"phase,omitempty"`
	Address   CatalogAddress   `json:"-"`
	Requires  []CatalogAddress `json:"-"`
	RefreshOf CatalogAddress   `json:"-"`
}

type CatalogAddress struct {
	Class string
	OID   uint32
}
