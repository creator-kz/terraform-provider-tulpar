terraform {
  required_version = ">= 1.5"
  required_providers {
    tulpar = {
      source  = "creator-kz/tulpar"
      version = "~> 0.4"
    }
  }
}

# The provider takes the API, the application and its secret from TULPAR_API, TULPAR_APP and TULPAR_SECRET, the site's
# CA from TULPAR_CA: no provider block is needed (examples/provider shows one).
