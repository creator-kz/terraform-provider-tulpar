resource "tulpar_drs_rule" "web_apart" {
  cluster = "c1"
  name    = "web-apart"
  type    = "apart"
  guests  = [101, 102]
}

resource "tulpar_drs_rule" "licensed" {
  cluster = "c1"
  name    = "licensed-nodes"
  type    = "node"
  guests  = [140]
  nodes   = ["evi01", "evi02"]
  policy  = "should"
}
