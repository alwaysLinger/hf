'use strict'
const io = require('socket.io-client')
const assert = require('node:assert/strict')
const version = require('socket.io-client/package.json').version
assert.equal(version, '2.5.0')
const [sender, receiver] = process.argv.slice(2).map(url =>
  io(url+'/orders', { transports:['websocket'], reconnection:false, forceNew:true }))
const deadline = setTimeout(()=>{throw Error('timeout waiting for event or ACK')}, 8000)
const wait = (socket, name) => new Promise((resolve, reject) => {
  socket.once(name, resolve)
  socket.once('connect_error', reject)
})
const emit = (socket, name) => new Promise(resolve => socket.emit(name,'r',resolve))
;(async()=>{
  await Promise.all([wait(sender,'connect'), wait(receiver,'connect')])
  assert.equal(await emit(receiver, 'join'), 'joined')
  const received = wait(receiver,'receipt')
  assert.equal(await emit(sender, 'paid'), 'sent')
  assert.equal(await received,42)
  assert.equal(await emit(receiver, 'leave'), 'left')
  console.log('INTEROP OK socket.io-client',version,'/orders via Redis, two servers, ACK and receipt=42')
})().catch(err=>{console.error(err);process.exitCode=1}).finally(()=>{
  clearTimeout(deadline)
  receiver.disconnect()
  sender.disconnect()
})
