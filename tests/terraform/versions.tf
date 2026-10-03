terraform {
  required_providers {
    random = {
      # host:port form of a provider source: the registry hostname of a
      # Terraform mirror registry, resolved through its service discovery at
      # https://<host>/.well-known/terraform.json. KURRA_TERRAFORM_HOST is
      # replaced with <registry hostname>:<registry port> by
      # tests/scripts/functional-terraform.sh and by hand in
      # tests/terraform/README.md. Same provider/version as the README's
      # curl walkthrough.
      source  = "KURRA_TERRAFORM_HOST/hashicorp/random"
      version = "3.9.0"
    }

    external = {
      source  = "KURRA_TERRAFORM_HOST/hashicorp/external"
      version = "2.4.1"
    }
    http = {
      source  = "KURRA_TERRAFORM_HOST/hashicorp/http"
      version = "3.6.1"
    }
    dns = {
      source  = "KURRA_TERRAFORM_HOST/hashicorp/dns"
      version = "3.6.1"
    }
    onepassword = {
      source = "KURRA_TERRAFORM_HOST/1password/onepassword"
      version = "3.3.1"
    }
  }
}
