-- shadowing
local x = 1
do
	local x = x + 1
	print("inner", x)
end
print("outer", x)

-- a local named like a global, and a global used after it
local function show(...)
	local print = print
	print("show", ...)
end
show(1, 2, 3)

-- methods and self
local Counter = {}
Counter.__index = Counter
function Counter.new(start)
	return setmetatable({ count = start }, Counter)
end
function Counter:bump(by)
	self.count += by
	return self
end
local c = Counter.new(10):bump(5):bump(1)
print("count", c.count)

-- recursion and closures
local function fact(n)
	if n <= 1 then
		return 1
	end
	return n * fact(n - 1)
end
local function adder(a)
	return function(b)
		a += b
		return a
	end
end
local add = adder(fact(5))
print("closure", add(1), add(2))

-- loops
local total = 0
for i = 1, 10, 2 do
	total += i
end
for k, v in { one = 1, two = 2 } do
	total += v
end
local n = 0
repeat
	local step = 3
	n += step
until n > step * 3
print("loops", total, n, total + n)

-- table keys and fields keep their names
local t = { alpha = 1, ["beta"] = 2 }
t.gamma = t.alpha + t.beta
print("table", t.alpha, t.beta, t.gamma)
-- many locals, so two-character names come out
local acc = 0
local v0 = 0
local v1 = 1
local v2 = 2
local v3 = 3
local v4 = 4
local v5 = 5
local v6 = 6
local v7 = 7
local v8 = 8
local v9 = 9
local v10 = 10
local v11 = 11
local v12 = 12
local v13 = 13
local v14 = 14
local v15 = 15
local v16 = 16
local v17 = 17
local v18 = 18
local v19 = 19
local v20 = 20
local v21 = 21
local v22 = 22
local v23 = 23
local v24 = 24
local v25 = 25
local v26 = 26
local v27 = 27
local v28 = 28
local v29 = 29
local v30 = 30
local v31 = 31
local v32 = 32
local v33 = 33
local v34 = 34
local v35 = 35
local v36 = 36
local v37 = 37
local v38 = 38
local v39 = 39
local v40 = 40
local v41 = 41
local v42 = 42
local v43 = 43
local v44 = 44
local v45 = 45
local v46 = 46
local v47 = 47
local v48 = 48
local v49 = 49
local v50 = 50
local v51 = 51
local v52 = 52
local v53 = 53
local v54 = 54
local v55 = 55
local v56 = 56
local v57 = 57
local v58 = 58
local v59 = 59
local v60 = 60
local v61 = 61
local v62 = 62
local v63 = 63
local v64 = 64
local v65 = 65
local v66 = 66
local v67 = 67
local v68 = 68
local v69 = 69
local v70 = 70
local v71 = 71
local v72 = 72
local v73 = 73
local v74 = 74
local v75 = 75
local v76 = 76
local v77 = 77
local v78 = 78
local v79 = 79
acc = v0 + v1 + v2 + v3 + v4 + v5 + v6 + v7 + v8 + v9 + v10 + v11 + v12 + v13 + v14 + v15 + v16 + v17 + v18 + v19 + v20 + v21 + v22 + v23 + v24 + v25 + v26 + v27 + v28 + v29 + v30 + v31 + v32 + v33 + v34 + v35 + v36 + v37 + v38 + v39 + v40 + v41 + v42 + v43 + v44 + v45 + v46 + v47 + v48 + v49 + v50 + v51 + v52 + v53 + v54 + v55 + v56 + v57 + v58 + v59 + v60 + v61 + v62 + v63 + v64 + v65 + v66 + v67 + v68 + v69 + v70 + v71 + v72 + v73 + v74 + v75 + v76 + v77 + v78 + v79
print("many", acc)

-- function declarations of every shape
function shout(s)
	return s .. "!"
end
local ns = { inner = {} }
function ns.inner.deep(a, ...)
	return a + select("#", ...)
end
function ns.inner:withSelf(...)
	return self == ns.inner, ...
end
function ns.fast(a)
	return a * 2
end
print("decls", shout("hey"), ns.inner.deep(1, 2, 3), ns.inner:withSelf(4, 5), ns.fast(21))
