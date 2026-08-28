terraform {
  required_providers {
    random = {
      # host:port form of a provider source — resolved via service
      # discovery at https://localhost:8080/.well-known/terraform.json.
      # Same provider/version as ../README.md's curl walkthrough.
      source  = "localhost:8080/hashicorp/random"
      version = "3.9.0"
    }
  }
}
