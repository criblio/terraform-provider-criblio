terraform {
  required_providers {
    criblio = {
      source  = "criblio/criblio"
      version = ">= 0.1.0"
    }
  }
}

provider "criblio" {
  organization_id = "beautiful-nguyen-y8y4azd"
  workspace_id    = "main"
  cloud_domain    = "cribl-playground.cloud"
}
resource "criblio_search_source" "lakehouse_otel" {
  count = 1

  # Shape mirrors a known-working example from another workspace — the
  # SearchSource schema is deliberately narrow. Cribl Search picks the
  # listener port itself based on `type`; host/port/tls do not belong here.
  id          = "otel-search-source"
  type        = "open_telemetry"
  description = "Terraform-managed OTLP ingest source for Cribl Search."
  disabled    = false
  host        = "0.0.0.0"
  port        = 9000

  # Cribl Search's OTLP ingest requires a shared bearer token — the API has
  # no "none" option. For this validation run the token is hardcoded inline
  # so there's no chance of TF_VAR_* resolving to an empty string; swap
  # this back to var.cribl_search_otel_token once we're past the Cribl
  # bug and ready to send real traffic.
  auth_tokens = [
    {
      description = "Lab validation token (replace before prod)"
      enabled     = true
      token       = "lab-otel-ingest-token"
    },
  ]
}