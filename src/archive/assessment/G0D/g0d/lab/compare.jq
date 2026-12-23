# Simple JSON normalization, no domain validation.
if $mode=="http" then
  map(if (.content_type | ((split(";")[0] // "") | ascii_downcase) | (.=="application/json" or endswith("+json")))
      then .raw |= fromjson else . end)
else
  ($keys|split(",")) as $k |
  (if $mode=="drain" then
    map(if $side=="source" then .done=true else del(.attempts,.receipts) end)
   else . end) |
  sort_by(. as $r | [$k[] | $r[.]])
end
