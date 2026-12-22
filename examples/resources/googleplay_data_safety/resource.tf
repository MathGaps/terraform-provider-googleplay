# The Data safety form of an app. Fill the form in once in Play Console, save it
# as a draft, and keep the file "Export to CSV" gives beside the configuration.
resource "googleplay_data_safety" "app" {
  package_name  = "com.example.app"
  safety_labels = file("${path.module}/data_safety.csv")
}
