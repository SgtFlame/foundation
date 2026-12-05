// The public form page's behaviour: show each field only while its
// condition holds over the answers above it. Without this script every
// field shows, and the server drops answers to hidden ones.
(function () {
  var form = document.getElementById('form')
  if (!form) return
  var fields = form.querySelectorAll('[data-field]')
  function answers() {
    var out = {}
    for (var i = 0; i < fields.length; i++) {
      var f = fields[i], id = f.getAttribute('data-field'), kind = f.getAttribute('data-input')
      if (f.hidden) continue
      var inputs = f.querySelectorAll('[name="' + id + '"]')
      if (kind === 'checkbox') { out[id] = inputs.length > 0 && inputs[0].checked; continue }
      if (kind === 'checkboxes') {
        var list = []
        for (var j = 0; j < inputs.length; j++) if (inputs[j].checked) list.push(inputs[j].value)
        if (list.length) out[id] = list
        continue
      }
      if (inputs.length && inputs[0].value !== '') out[id] = kind === 'number' && f.getAttribute('data-kind') === 'number' ? Number(inputs[0].value) : inputs[0].value
    }
    return out
  }
  function update() {
    var a = {}
    for (var i = 0; i < fields.length; i++) {
      var f = fields[i], c = f.getAttribute('data-condition')
      var show = !c || holds(JSON.parse(c), a)
      f.hidden = !show
      var controls = f.querySelectorAll('input, select, textarea')
      for (var j = 0; j < controls.length; j++) controls[j].disabled = !show
      if (show) { var now = answers(); a = now }
    }
  }
  form.addEventListener('input', update)
  form.addEventListener('change', update)
  update()
})()
