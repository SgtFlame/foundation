// The public form page's behaviour. Without this script every field and
// every step shows, files go with the submission, and the server drops
// answers to hidden fields; with it:
//   - each field shows only while its condition holds over the answers
//     above it;
//   - a form with steps shows one step at a time, with Back and Next;
//   - a file is uploaded as soon as it is chosen, and the submission
//     carries the signed reference the server gives back;
//   - in an iframe (embed.js) the page posts its height to its parent.
(function () {
  function postHeight() {
    if (window.parent === window) return
    window.parent.postMessage({ type: 'axiom-form-height', height: document.documentElement.scrollHeight }, '*')
  }
  if (window.parent !== window) {
    if (window.ResizeObserver) new ResizeObserver(postHeight).observe(document.documentElement)
    window.addEventListener('load', postHeight)
    postHeight()
  }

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
      if (show) a = answers()
    }
  }
  form.addEventListener('input', update)
  form.addEventListener('change', update)
  update()

  // Steps
  var steps = form.querySelectorAll('[data-step]')
  var at = 0
  if (steps.length > 1) {
    form.classList.add('js-steps')
    var nav = form.querySelector('.nav'), send = nav.querySelector('[type=submit]')
    var back = document.createElement('button')
    back.type = 'button'; back.className = 'back'; back.textContent = 'Back'
    var next = document.createElement('button')
    next.type = 'button'; next.textContent = 'Next'
    nav.insertBefore(back, send); nav.insertBefore(next, send)
    var show = function (i, focus) {
      at = Math.max(0, Math.min(steps.length - 1, i))
      for (var j = 0; j < steps.length; j++) steps[j].hidden = j !== at
      back.hidden = at === 0
      next.hidden = at === steps.length - 1
      send.hidden = at !== steps.length - 1
      if (focus) steps[at].querySelector('h2').focus()
      postHeight()
    }
    back.addEventListener('click', function () { show(at - 1, true) })
    next.addEventListener('click', function () { show(at + 1, true) })
    // Enter on an earlier step moves on rather than sending
    form.addEventListener('keydown', function (e) {
      if (e.key === 'Enter' && at < steps.length - 1 && e.target.tagName === 'INPUT' && e.target.type !== 'file') {
        e.preventDefault(); show(at + 1, true)
      }
    })
    // open the first step with a problem, else the first
    var first = 0, bad = form.querySelector('[aria-invalid=true], .error')
    for (var k = 0; bad && k < steps.length; k++) if (steps[k].contains(bad)) { first = k; break }
    show(first, false)
  }

  // Uploads as soon as a file is chosen
  var upload = form.getAttribute('data-upload')
  var stamp = form.querySelector('[name=_stamp]')
  if (upload && window.fetch && window.FormData) {
    form.addEventListener('submit', function (e) {
      var busy = form.querySelector('[data-busy]')
      if (busy) { e.preventDefault(); var n = busy.closest('[data-field]').querySelector('.attached'); n.textContent = 'Wait until the file is uploaded, then send.' }
    })
    var inputs = form.querySelectorAll('input[type=file]')
    for (var i = 0; i < inputs.length; i++) inputs[i].addEventListener('change', function (e) {
      var input = e.target, id = input.name || input.getAttribute('data-name')
      var box = input.closest('[data-field]'), note = box.querySelector('.attached')
      var file = input.files && input.files[0]
      if (!file) return
      input.setAttribute('data-name', id)
      var body = new FormData()
      body.append('field', id); body.append('_stamp', stamp.value); body.append('file', file)
      note.hidden = false; note.textContent = 'Uploading ' + file.name + '…'
      note.setAttribute('role', 'status')
      input.setAttribute('data-busy', '1')
      fetch(upload, { method: 'POST', body: body, credentials: 'omit' }).then(function (r) {
        return r.json().then(function (j) { return { ok: r.ok, j: j } })
      }).then(function (res) {
        input.removeAttribute('data-busy')
        if (!res.ok) { note.textContent = res.j.error || 'The file could not be attached.'; return }
        var hidden = box.querySelector('input[type=hidden][name="' + id + '"]')
        if (!hidden) { hidden = document.createElement('input'); hidden.type = 'hidden'; hidden.name = id; box.insertBefore(hidden, input) }
        hidden.value = res.j.ref
        input.removeAttribute('name') // the reference goes instead of the file
        input.value = ''
        note.textContent = 'Attached: ' + res.j.name + ' (' + res.j.sizeText + '). Choose another file to replace it.'
      }, function () {
        input.removeAttribute('data-busy')
        note.textContent = 'The file will be sent with your answers.'
      })
    })
  }
})()
