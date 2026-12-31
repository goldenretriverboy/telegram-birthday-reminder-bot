package migrations

import _ "embed"

//go:embed 001.sql
var Initial string

//go:embed 002.sql
var Reminders string

//go:embed 003.sql
var CombinedDelivery string
