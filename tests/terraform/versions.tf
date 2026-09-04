terraform {
  required_providers {
    random = {
      # host:port form of a provider source — resolved via service
      # discovery at https://localhost:8080/.well-known/terraform.json.
      # Same provider/version as ../README.md's curl walkthrough.
      source  = "localhost:8080/hashicorp/random"
      version = "3.9.0"
    }

    external = {
      source  = "localhost:8080/hashicorp/external"
      version = "2.4.1"
    }
    http = {
      source  = "localhost:8080/hashicorp/http"
      version = "3.6.1"
    }
    dns = {
      source  = "localhost:8080/hashicorp/dns"
      version = "3.6.1"
    }
    onepassword = {
      source = "localhost:8080/1password/onepassword"
      version = "3.3.1"
    }
  }
}
