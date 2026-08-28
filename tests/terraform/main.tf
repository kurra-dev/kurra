# Manual cache-validation fixture — not real infrastructure. A single
# resource from the provider declared in versions.tf, just enough for
# `terraform init` to exercise the provider registry protocol end to end;
# never `apply`d.
resource "random_pet" "this" {}
