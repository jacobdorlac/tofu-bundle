terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}

variable "floci_endpoint" {
  type = string
}

provider "aws" {
  region                      = "us-east-1"
  access_key                  = "test"
  secret_key                  = "test"
  skip_credentials_validation = true
  skip_requesting_account_id  = true
  skip_metadata_api_check     = true
  skip_region_validation     = true
  s3_use_path_style           = true

  endpoints {
    s3 = var.floci_endpoint
  }
}

resource "aws_s3_bucket" "fixture" {
  bucket = "tofu-bundle-floci-fixture"
}
