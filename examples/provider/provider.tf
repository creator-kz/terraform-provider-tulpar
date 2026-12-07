terraform {
  required_providers {
    tulpar = {
      source  = "creator-kz/tulpar"
      version = "~> 0.4"
    }
  }
}

# The endpoint, the application and its secret may come from TULPAR_API, TULPAR_APP and TULPAR_SECRET; the site's
# CA from TULPAR_CA.
provider "tulpar" {
  endpoint = "https://console.example:8444"
  app      = "terraform"
  ca_file  = "tulpar-ca.pem"
}
