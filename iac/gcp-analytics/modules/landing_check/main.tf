# Every difference between a landing table and the OLAP contract, reported
# together. Columns the contract
# doesn't list are allowed. max_staleness isn't compared: tables.get doesn't
# report it, and the ensure DDL sets it on every run.

variable "contract" {
  description = "Contract landing tables by name: table_id, columns (name => type), primary_key, partition_column, clustering."
  type = map(object({
    table_id         = string
    columns          = map(string)
    primary_key      = list(string)
    partition_column = optional(string)
    clustering       = list(string)
  }))
}

variable "observed" {
  description = "data.google_bigquery_table results by contract table name."
  type        = any
}

variable "layout_label" {
  description = "Label every partitioned landing table carries once its layout matches the contract."
  type = object({
    key   = string
    value = string
  })
}

locals {
  type_aliases = {
    INTEGER = "INT64"
    FLOAT   = "FLOAT64"
    BOOLEAN = "BOOL"
    RECORD  = "STRUCT"
  }

  want = {
    for name, table in var.contract : name => merge(table, {
      columns = {
        for column, type in table.columns : column => lookup(
          local.type_aliases,
          upper(trimspace(split("(", type)[0])),
          upper(trimspace(split("(", type)[0])),
        )
      }
    })
  }

  # tables.get gives a repeated field the type of one element, with
  # mode = "REPEATED". Every contract column is a scalar, so an array is
  # reported as ARRAY<type>. NULLABLE (or no mode) and REQUIRED both pass: the
  # contract doesn't say whether a column is nullable, and Datastream makes the
  # primary key columns REQUIRED.
  got = {
    for name, table in var.observed : name => {
      columns = {
        for field in jsondecode(table.schema) : field.name => format(
          upper(try(field.mode, "NULLABLE")) == "REPEATED" ? "ARRAY<%s>" : "%s",
          lookup(
            local.type_aliases,
            upper(trimspace(split("(", field.type)[0])),
            upper(trimspace(split("(", field.type)[0])),
          ),
        )
      }
      primary_key  = try(tolist(table.table_constraints[0].primary_key[0].columns), [])
      partitioning = try("${table.time_partitioning[0].type} on ${table.time_partitioning[0].field}", "none")
      layout_label = lookup(merge(try(table.labels, {}), try(table.effective_labels, {})), var.layout_label.key, "")
      clustering   = try(tolist(table.clustering), [])
    }
  }

  problems = flatten([
    for name, want in local.want : [
      for problem in concat(
        [
          for column, type in want.columns : (
            lookup(local.got[name].columns, column, null) == null
            ? "column ${column} is missing"
            : "column ${column} is ${local.got[name].columns[column]}, the contract says ${type}"
          ) if lookup(local.got[name].columns, column, null) != type
        ],
        jsonencode(sort(local.got[name].primary_key)) == jsonencode(sort(want.primary_key)) ? [] : [
          "primary key is (${join(", ", local.got[name].primary_key)}), the contract says (${join(", ", want.primary_key)})",
        ],
        want.partition_column == null || local.got[name].partitioning == "DAY on ${coalesce(want.partition_column, "-")}" ? [] : [
          "partitioning is ${local.got[name].partitioning}, the contract says DAY on ${coalesce(want.partition_column, "-")}",
        ],
        want.partition_column == null || local.got[name].layout_label == var.layout_label.value ? [] : [
          "label ${var.layout_label.key} is \"${local.got[name].layout_label}\", the contract says \"${var.layout_label.value}\"",
        ],
        jsonencode(local.got[name].clustering) == jsonencode(want.clustering) ? [] : [
          "clustering is (${join(", ", local.got[name].clustering)}), the contract says (${join(", ", want.clustering)})",
        ],
      ) : "${want.table_id}: ${problem}"
    ]
  ])
}

resource "terraform_data" "verified" {
  count = length(var.contract) > 0 ? 1 : 0

  input = sort([for table in values(var.contract) : table.table_id])

  lifecycle {
    precondition {
      condition     = length(local.problems) == 0
      error_message = "landing tables don't match the OLAP contract; a table in an older layout needs dbadmin olap-landing-layout --migrate:\n${join("\n", local.problems)}"
    }
  }
}

output "problems" {
  description = "Every difference between a landing table and the contract."
  value       = local.problems
}
