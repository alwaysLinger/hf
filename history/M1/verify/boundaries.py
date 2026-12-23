"""Observed default-API differences are reported, never counted as passing matches."""
expected={
 "config":{
  "config_map_wildcard_order":([8082,8081],[8081,8082]),
  "provider_mixed_array":({"audit":"AuditListener","0":"LogListener"},
        {"error":'provider 1: "listeners": cannot mix string keys and list items'}),
  "provider_priority_input_after_merge":("Shared","Local"),
 },
 "bindings":{
  "di_unregistered_invoice_service":(True,False),
  "di_printer_factory_calls_before_get":(0,1),
  "event_order_paid_listeners":(["audit","update_order","send_receipt"],["send_receipt"]),
 }
}
