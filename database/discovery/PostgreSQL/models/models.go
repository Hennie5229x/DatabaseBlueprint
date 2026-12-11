package models

type Schema struct {
	Name string
}

type Type struct {
	OID                 uint32
	SchemaName          string
	Name                string
	Kind                string
	BaseType            string
	BaseTypeOID         uint32
	NotNull             bool
	DefaultExpression   string
	DomainChecks        string
	RangeSubtype        string
	RangeSubtypeOID     uint32
	SubtypeOpclass      string
	RangeCollation      string
	CanonicalFunction   string
	SubtypeDiffFunction string
	MultirangeName      string
	EnumLabels          []string
	Attributes          []CompositeAttribute
}

type CompositeAttribute struct {
	Name      string
	DataType  string
	Collation string
	TypeOID   uint32
}

type TypeDependency struct {
	TypeOID      uint32
	DependsOnOID uint32
}

type Table struct {
	OID          uint32
	SchemaName   string
	Name         string
	Comment      string
	HasComment   bool
	PartitionKey string
}

type Partition struct {
	OID          uint32
	SchemaName   string
	Name         string
	ParentSchema string
	ParentName   string
	Bound        string
	PartitionKey string
	Depth        int
}

type ForeignTable struct {
	OID        uint32
	SchemaName string
	Name       string
	ServerName string
	Options    string
	Columns    string
}

type Column struct {
	TableOID          uint32
	SchemaName        string
	TableName         string
	Ordinal           int
	Name              string
	DataType          string
	Nullable          bool
	DefaultExpression string
	IdentityMode      string
	IdentityStart     string
	IdentityIncrement string
	IdentityMin       string
	IdentityMax       string
	IdentityCache     string
	IdentityCycles    bool
	GeneratedMode     string
	GeneratedExpr     string
	Collation         string
	Comment           string
	HasComment        bool
}

type TableConstraint struct {
	TableOID       uint32
	SchemaName     string
	TableName      string
	Name           string
	Kind           string
	Definition     string
	ReferencedName string
}

type Index struct {
	OID             uint32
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
	OID                  uint32
	SchemaName           string
	Name                 string
	IdentityArguments    string
	Kind                 string
	Definition           string
	HasTableDependencies bool
	HasViewDependencies  bool
	IsTriggerFunction    bool
}

type RoutineDependency struct {
	RoutineOID   uint32
	DependsOnOID uint32
}

type View struct {
	OID            uint32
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

type ViewDependency struct {
	ViewOID      uint32
	DependsOnOID uint32
}

type Trigger struct {
	OID        uint32
	SchemaName string
	TableName  string
	TableKind  string
	Name       string
	Definition string
	Enabled    string
}

type Sequence struct {
	SchemaName  string
	Name        string
	DataType    string
	StartValue  string
	IncrementBy string
	MinValue    string
	MaxValue    string
	CacheSize   string
	Cycles      bool
	OwnerSchema string
	OwnerTable  string
	OwnerColumn string
	IsIdentity  bool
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
	File  string `json:"file"`
	Name  string `json:"name"`
	Order int    `json:"order"`
}
