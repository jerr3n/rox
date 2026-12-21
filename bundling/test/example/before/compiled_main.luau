local l = 0.15915494309189535
local m = 6.283185307179586
local n = 3.141592653589793
for o = 1, 2400 do
	do
		local p = (n * o) / 1200
		local f = p * l
		local b
		do
			local a = f + 0.5
			if a == 1 / 0 or a == -1 / 0 then
				b = a
			else
				b = a - a % 1
			end
		end
		local q = (f - b) * m
		do
			local r = 0
			local s = 10
			local g = 0
			for t = r, s do
				local h
				do
					local c = t
					local i
					do
						local u = -1
						local v = c
						i = u ^ v
					end
					local j
					do
						local w = q
						local x = 2 * c + 1
						j = w ^ x
					end
					local k
					do
						local d = 2 * c + 1
						assert(d >= 0 and d % 1 == 0, "n must be a non-negative integer")
						local e = 1
						for y = 1, d do
							e = e * y
						end
						k = e
					end
					h = i * j / k
				end
				g += h
			end
		end
	end
end
