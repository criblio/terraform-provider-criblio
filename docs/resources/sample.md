---
page_title: "criblio_sample Resource - terraform-provider-criblio"
description: Manage a worker-group data sample and its event content.
---

# criblio_sample (Resource)

Manages a worker-group data sample. Set `is_template = true` to make it available to datagen sources. Reference the sample ID in a source in the same worker group so Terraform creates the sample first and destroys the source first. References configured outside this Terraform dependency graph must be managed separately.

## Example usage

```terraform
resource "criblio_sample" "web" {
  group_id    = "default"
  sample_name = "web-access"
  is_template = true
  content = jsonencode([
    { _raw = "GET /health 200", host = "web-01" }
  ])
}

resource "criblio_source" "web" {
  group_id = criblio_sample.web.group_id
  id       = "web-datagen"
  input_datagen = {
    type = "datagen"
    samples = [{
      sample         = criblio_sample.web.id
      events_per_sec = 1
    }]
  }
}
```

## Content, refresh and import

Cribl accepts event objects in `context.events` on `POST /system/samples` and `PATCH /system/samples/{id}`. Terraform reads settings with `GET /system/samples/{id}` and deletes the sample with `DELETE /system/samples/{id}`. These endpoints are scoped to `/m/{group_id}`.

The separate `GET /system/samples/{id}/content` endpoint renders timestamp placeholders and can add a missing `_time`. Terraform therefore keeps the last applied `content` in state. A change to configured events updates the existing sample in place, including when a source references it. Refresh detects metadata changes and deletion. It cannot detect edits made directly to the stored events. Applying a settings-only change preserves those remote events.

## Schema

| Attribute | Type | Behavior |
| --- | --- | --- |
| `group_id` | String | Required. Worker group ID. Changing groups replaces the sample. |
| `sample_name` | String | Required. Display name in Cribl. |
| `content` | String | Required. A non-empty JSON array of event objects. Use `jsonencode(...)` or `file(...)` with a JSON array file. |
| `id` | String | Computed. Cribl-assigned ID used by consuming sources. |
| `is_template` | Boolean | Optional. Set to true for datagen. Defaults to false. |
| `ts_template_field` | String | Optional. Event field containing the timestamp template. |
| `description` | String | Optional. Description shown in Cribl. |
| `tags` | String | Optional. Comma-separated tags. |
| `ttl` | Number | Optional. Hours until expiration after last use. Omit for a persistent sample. |

## Import

Import a worker-group sample using its group and ID.

```shell
terraform import criblio_sample.web '{"group_id":"default","id":"abc123"}'
```

Import restores metadata and leaves `content` unset in state. Supply the original event template in configuration before applying. The first apply writes those configured events over the existing content, even when the two are identical. Subsequent plans are clean when configuration and metadata match.
