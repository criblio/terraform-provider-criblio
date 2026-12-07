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
