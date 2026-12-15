# The English (United States) store listing of an app. A listing that already
# exists for the language is taken over: no import is needed first.
resource "googleplay_listing" "en_us" {
  package_name      = "com.example.app"
  language          = "en-US"
  title             = "Example App"
  short_description = "Does one thing, and does it well."
  full_description  = <<-EOT
    Example App does one thing, and does it well.

    No ads, no accounts, no tracking.
  EOT
  video             = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
}

# One listing per language, from a map of texts. Long descriptions are best
# kept in files: full_description = file("listings/${each.key}.txt").
locals {
  listings = {
    "ru-RU" = {
      title = "Пример"
      short = "Делает одно, и хорошо."
      full  = "Пример делает одно, и делает это хорошо."
    }
    "uk" = {
      title = "Приклад"
      short = "Робить одне, і добре."
      full  = "Приклад робить одне, і робить це добре."
    }
  }
}

resource "googleplay_listing" "translations" {
  for_each = local.listings

  package_name      = "com.example.app"
  language          = each.key
  title             = each.value.title
  short_description = each.value.short
  full_description  = each.value.full
}
